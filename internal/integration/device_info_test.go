package integration

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func deviceRows(t *testing.T, db *stack, table string) string {
	t.Helper()
	var out string
	ctx := t.Context()
	statement := `SELECT coalesce(jsonb_agg(jsonb_build_object(
		'session', session_id, 'index', entry_index, 'at', received_at,
		'status', status, 'version', version, 'api', api_level,
		'allow', allow_local_binding, 'prepare', supports_prepare_bind,
		'ids', bound_app_ids, 'ready', supports_device_ready,
		'new', new_binding_procedure, 'unbind', unbind_to_system_clean_page
	) ORDER BY received_at, session_id, entry_index), '[]')::text FROM strap_auth_info`
	if table == "strap_connection_size" {
		statement = `SELECT coalesce(jsonb_agg(jsonb_build_object(
			'session', session_id, 'index', entry_index, 'at', received_at, 'n', n
		) ORDER BY received_at, session_id, entry_index), '[]')::text FROM strap_connection_size`
	}
	if err := pgx.BeginFunc(ctx, db.sql, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, statement).Scan(&out)
	}); err != nil {
		t.Fatalf("%s rows: %v", table, err)
	}
	return out
}

func TestDeviceInfoFromProbe(t *testing.T) {
	s := newStack(t)
	catalog := catalogPart(t, catalogEntry{Code: "probe"})
	probe := probePart(t,
		`{"kind":"feature_blob","receivedAt":"2026-06-22T06:00:00Z","hex":"0201010101"}`,
		`{"kind":"auth_info","receivedAt":"2026-06-22T06:00:01Z","hex":"1000010102000001010001"}`,
		`{"kind":"connection_size","receivedAt":"2026-06-22T06:00:02Z","hex":"02f400"}`)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	result := s.uploadOK(t, sessionPart(t, "device-info", at, at), catalog, map[string][]byte{"probe": probe})
	p := result.Types["probe"]
	if !result.Complete || p.Rows != 3 || p.Status != "accepted" || len(p.Warnings) != 0 {
		t.Fatalf("probe result: %+v", p)
	}

	wantAuth := `[{"allow":0,"api":2,"at":"2026-06-22T06:00:01+00:00","ids":[0],"index":1,"new":null,"prepare":1,"ready":1,"session":"device-info","status":1,"unbind":null,"version":1}]`
	wantSize := `[{"at":"2026-06-22T06:00:02+00:00","index":2,"n":244,"session":"device-info"}]`
	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		sameJSON(t, deviceRows(t, db, "strap_auth_info"), wantAuth)
		sameJSON(t, deviceRows(t, db, "strap_connection_size"), wantSize)
	}
}

func TestDeviceInfoUnestablishedFeatureKeepsTailRaw(t *testing.T) {
	s := newStack(t)
	catalog := catalogPart(t, catalogEntry{Code: "probe"})
	probe := probePart(t,
		`{"kind":"auth_info","receivedAt":"2026-06-22T06:00:01Z","hex":"1000010102000001"}`)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	result := s.uploadOK(t, sessionPart(t, "device-unestablished", at, at), catalog, map[string][]byte{"probe": probe})
	p := result.Types["probe"]
	if !result.Complete || p.Rows != 1 || p.Status != "accepted" || len(p.Warnings) != 1 ||
		!strings.HasPrefix(p.Warnings[0], "auth_info_tail_unparsed offset=") {
		t.Fatalf("probe result: %+v", p)
	}
	if n := s.countWhere(t, "strap_auth_info", "supports_device_ready IS NULL AND bound_app_ids IS NULL"); n != 1 {
		t.Fatalf("decoded auth rows = %d, want one with a null tail", n)
	}
}

func TestDeviceInfoTruncatedReplyIsPartial(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	catalog := catalogPart(t, catalogEntry{Code: "probe"}, catalogEntry{Code: "0x01", RoundStart: istWallClock(at)})
	probe := probePart(t,
		`{"kind":"connection_size","receivedAt":"2026-06-22T06:00:00Z","hex":"02f4"}`)
	blobs := map[string][]byte{"probe": probe, "0x01": activityMinute(83, 17)}
	recorder := s.upload(t, appClient, sessionPart(t, "device-truncated", at, at), catalog, blobs)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	result := decodeResult(t, recorder)
	p := result.Types["probe"]
	if result.Complete || p.Status != "partial" || p.Rows != 0 || p.DataThrough != nil || len(p.Warnings) != 1 ||
		!strings.HasPrefix(p.Warnings[0], "type_rejected key=probe reason=device_info_malformed offset=") {
		t.Fatalf("truncated connection size: %+v", result)
	}
	if sibling := result.Types["0x01"]; sibling.Status != "accepted" || sibling.DataThrough == nil {
		t.Fatalf("sibling type: %+v", sibling)
	}
	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		if n := db.count(t, "strap_auth_info") + db.count(t, "strap_connection_size"); n != 0 {
			t.Fatalf("decoded device rows = %d, want 0", n)
		}
		if raw := db.rawHex(t, "device-truncated"); raw["probe"] != hex.EncodeToString(probe) {
			t.Fatalf("raw bytes changed: %v", raw)
		}
		if day := db.daily(t, "2026-06-22"); day.Steps == nil || *day.Steps != 17 {
			t.Fatal("truncated device reply erased the sibling minutes")
		}
	}
}

func sameJSON(t *testing.T, got, want string) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal([]byte(got), &gotValue); err != nil {
		t.Fatalf("decode %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatalf("decode %s: %v", want, err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("rows = %s, want %s", got, want)
	}
}
