package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/parse"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/jackc/pgx/v5"
)

const testBoundary = "helio-test"

type part struct {
	name     string
	filename string
	body     string
	headers  map[string]string
}

func buildUpload(t *testing.T, parts []part) ([]byte, string) {
	t.Helper()
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	if err := writer.SetBoundary(testBoundary); err != nil {
		t.Fatalf("SetBoundary: %v", err)
	}
	for _, item := range parts {
		header := textproto.MIMEHeader{}
		disposition := fmt.Sprintf(`form-data; name=%q`, item.name)
		if item.filename != "" {
			disposition += fmt.Sprintf(`; filename=%q`, item.filename)
		}
		header.Set("Content-Disposition", disposition)
		for key, value := range item.headers {
			header.Set(key, value)
		}
		partWriter, err := writer.CreatePart(header)
		if err != nil {
			t.Fatalf("CreatePart: %v", err)
		}
		if _, err := partWriter.Write([]byte(item.body)); err != nil {
			t.Fatalf("part write: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return buffer.Bytes(), "multipart/form-data; boundary=" + testBoundary
}

const validSessionJSON = `{"sessionId":"session-1","startedAt":"2026-10-01T00:00:00Z",` +
	`"endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01","batteryPercent":80}`

const validCatalogJSON = `{"sessionId":"session-1","chunked":[]}`

func validUpload(t *testing.T) ([]byte, string) {
	t.Helper()
	return buildUpload(t, []part{
		{name: "session", filename: "session.json", body: validSessionJSON},
		{name: "catalog", filename: "catalog.json", body: validCatalogJSON},
		{name: "0x01_raw.bin", filename: "0x01_raw.bin", body: "raw-bytes"},
	})
}

func ingestMux(t *testing.T, keys auth.KeySet, nonces *fakeNonces, ingest *stubIngest) http.Handler {
	t.Helper()
	return newMux(offlineStore(t), testConfig(keys), ingest.run, (&stubProfile{}).update, nonces)
}

func postIngest(t *testing.T, handler http.Handler, keys auth.KeySet, body []byte, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/ingest", bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	signRequest(t, keys, "phone", req, body)
	return serve(handler, req)
}

func TestIngestAcceptsValidUpload(t *testing.T) {
	keys := testKeys()
	nonces := newFakeNonces()
	ingest := &stubIngest{result: ingest.Result{
		SessionID: "session-1",
		Complete:  true,
		Types: map[string]ingest.TypeResult{
			"0x01": {Status: "accepted", Rows: 3},
		},
	}}
	handler := ingestMux(t, keys, nonces, ingest)
	body, contentType := validUpload(t)

	recorder := postIngest(t, handler, keys, body, contentType)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if ingest.calls != 1 {
		t.Fatalf("service calls = %d, want 1", ingest.calls)
	}
	if ingest.meta.ID != "session-1" || ingest.meta.DeviceMAC != "02:00:00:00:00:01" {
		t.Fatalf("meta = %+v", ingest.meta)
	}
	if ingest.meta.BatteryPct == nil || *ingest.meta.BatteryPct != 80 {
		t.Fatalf("battery = %v", ingest.meta.BatteryPct)
	}
	if ingest.meta.StartedAt.IsZero() || ingest.meta.EndedAt.IsZero() {
		t.Fatalf("timestamps not parsed: %+v", ingest.meta)
	}
	if string(ingest.blobs["0x01"]) != "raw-bytes" {
		t.Fatalf("blob = %q", ingest.blobs["0x01"])
	}
	if string(ingest.catalog) != validCatalogJSON {
		t.Fatalf("catalog = %q", ingest.catalog)
	}

	var body2 struct {
		SessionID string                     `json:"sessionId"`
		Complete  bool                       `json:"complete"`
		Types     map[string]json.RawMessage `json:"types"`
		Warnings  []string                   `json:"warnings"`
	}
	decodeJSON(t, recorder, &body2)
	if body2.SessionID != "session-1" || !body2.Complete {
		t.Fatalf("response = %+v", body2)
	}
	if body2.Warnings == nil {
		t.Fatal("warnings serialized as null")
	}
}

func realIngestMux(t *testing.T, keys auth.KeySet, st *store.Store) http.Handler {
	t.Helper()
	run := func(ctx context.Context, meta store.SessionMeta, catalog []byte,
		blobs map[string][]byte) (ingest.Result, error) {
		return ingest.Run(ctx, st, meta, catalog, blobs)
	}
	return newMux(st, testConfig(keys), run, (&stubProfile{}).update, newFakeNonces())
}

type ingestResponse struct {
	Complete bool `json:"complete"`
	Types    map[string]struct {
		Status   string   `json:"status"`
		Warnings []string `json:"warnings"`
	} `json:"types"`
	Warnings []string `json:"warnings"`
}

func decodeIngestResponse(t *testing.T, recorder *httptest.ResponseRecorder) ingestResponse {
	t.Helper()
	var response ingestResponse
	decodeJSON(t, recorder, &response)
	return response
}

func TestIngestStoresEveryRawPartKey(t *testing.T) {
	keys := testKeys()
	st := testStore(t)
	handler := realIngestMux(t, keys, st)

	payloads := map[string]string{
		"0x07":      "activity-bytes",
		"0x4C":      "heart-rate-bytes",
		"ch0049_08": "readiness-bytes",
		"ch0022_0c": "\x0d\x01\x00",
		"probe":     "[]",
	}
	order := []string{"0x07", "0x4C", "ch0049_08", "ch0022_0c", "probe"}
	parts := []part{
		{name: "session", body: validSessionJSON},
		{name: "catalog", body: validCatalogJSON},
	}
	for _, code := range order {
		parts = append(parts, part{name: code + "_raw.bin", body: payloads[code]})
	}

	body, contentType := buildUpload(t, parts)
	recorder := postIngest(t, handler, keys, body, contentType)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	response := decodeIngestResponse(t, recorder)
	if !response.Complete {
		t.Fatalf("complete = false: %s", recorder.Body.String())
	}
	for _, code := range order {
		entry, ok := response.Types[code]
		if !ok {
			t.Fatalf("%s missing from types: %s", code, recorder.Body.String())
		}
		wantStatus := "raw_only"
		if code == "probe" || code == "ch0022_0c" {
			wantStatus = "accepted"
		}
		if entry.Status != wantStatus {
			t.Fatalf("%s status = %q, want %s", code, entry.Status, wantStatus)
		}
		if entry.Warnings == nil {
			t.Fatalf("%s warnings serialized as null", code)
		}
		if len(entry.Warnings) != 0 {
			t.Fatalf("%s warnings = %v, want none", code, entry.Warnings)
		}
	}
	if len(response.Warnings) != 0 {
		t.Fatalf("top-level warnings = %v, want none for known keys", response.Warnings)
	}

	hashes := rawBlobHashes(t, st, "session-1")
	if len(hashes) != len(payloads) {
		t.Fatalf("raw_blobs rows = %d, want %d", len(hashes), len(payloads))
	}
	for code, payload := range payloads {
		want := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
		if hashes[code] != want {
			t.Fatalf("%s sha256 = %s, want %s", code, hashes[code], want)
		}
	}
}

func TestIngestStoresUnknownWellFormedPart(t *testing.T) {
	keys := testKeys()
	st := testStore(t)
	handler := realIngestMux(t, keys, st)

	body, contentType := buildUpload(t, []part{
		{name: "session", body: validSessionJSON},
		{name: "catalog", body: validCatalogJSON},
		{name: "0x5A_raw.bin", body: "new-firmware-bytes"},
	})
	recorder := postIngest(t, handler, keys, body, contentType)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	response := decodeIngestResponse(t, recorder)
	entry, ok := response.Types["0x5A"]
	if !ok || entry.Status != "raw_only" {
		t.Fatalf("0x5A = %+v, want raw_only: %s", entry, recorder.Body.String())
	}
	if !slices.Contains(response.Warnings, "unknown_part 0x5A") {
		t.Fatalf("warnings = %v, want unknown_part naming 0x5A", response.Warnings)
	}
	hashes := rawBlobHashes(t, st, "session-1")
	want := fmt.Sprintf("%x", sha256.Sum256([]byte("new-firmware-bytes")))
	if hashes["0x5A"] != want {
		t.Fatalf("0x5A sha256 = %s, want %s", hashes["0x5A"], want)
	}
}

func TestIngestPrepareRejectsPartOverCap(t *testing.T) {
	cases := []struct {
		name string
		part part
	}{
		{"normal part", part{name: "0x4C_raw.bin", body: strings.Repeat("a", int(maxIngestPart)+1)}},
		{"large 0x07 part", part{name: "0x07_raw.bin", body: strings.Repeat("a", int(maxIngestLargePart)+1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, contentType := buildUpload(t, []part{
				{name: "session", body: validSessionJSON},
				{name: "catalog", body: validCatalogJSON},
				tc.part,
			})
			req := httptest.NewRequest(http.MethodPost, "/api/ingest", bytes.NewReader(body))
			req.Header.Set("Content-Type", contentType)

			var failure *middleware.Error
			if _, err := (&ingestHandler{}).prepare(req, body); !errors.As(err, &failure) {
				t.Fatalf("err = %v, want a middleware error", err)
			}
			if failure.Status != http.StatusRequestEntityTooLarge || failure.Code != middleware.CodePayloadTooLarge {
				t.Fatalf("failure = %+v, want 413 payload_too_large", failure)
			}
		})
	}
}

// sizedUpload pads parts[pad] so that the whole multipart body, envelope
// included, is exactly size bytes.
func sizedUpload(t *testing.T, parts []part, pad int, size int64) ([]byte, string) {
	t.Helper()
	parts = slices.Clone(parts)
	parts[pad].body = ""
	base, _ := buildUpload(t, parts)
	parts[pad].body = strings.Repeat("a", int(size)-len(base))
	return buildUpload(t, parts)
}

func TestIngestSizeCaps(t *testing.T) {
	keys := testKeys()
	session := part{name: "session", body: validSessionJSON}
	catalog := part{name: "catalog", body: validCatalogJSON}
	small := part{name: "0x01_raw.bin", body: "x"}
	log07 := part{name: "0x07_raw.bin"}
	big4C := part{name: "0x4C_raw.bin"}

	cases := []struct {
		name  string
		parts []part
		pad   int
		size  int64
		code  string // empty means 200
	}{
		{"normal at cap", []part{session, catalog, big4C}, 2, maxIngestBody, ""},
		{"normal one over", []part{session, catalog, big4C}, 2, maxIngestBody + 1, "payload_too_large"},
		{"normal at large cap", []part{session, catalog, big4C}, 2, maxIngestLargeBody, "payload_too_large"},
		{"0x07 at normal cap", []part{session, catalog, log07}, 2, maxIngestBody, ""},
		{"0x07 one over normal cap", []part{session, catalog, log07}, 2, maxIngestBody + 1, ""},
		{"0x07 at large cap", []part{session, catalog, log07}, 2, maxIngestLargeBody, ""},
		{"0x07 one over large cap", []part{session, catalog, log07}, 2, maxIngestLargeBody + 1, "payload_too_large"},
		{"0x07 with a sibling over normal cap", []part{session, catalog, log07, small}, 2, maxIngestBody + 1, "payload_too_large"},
		{"0x07 with an unknown sibling", []part{session, catalog, log07, {name: "0x5A_raw.bin", body: "x"}}, 2,
			maxIngestBody + 1, "payload_too_large"},
		{"0x07 with probe", []part{session, catalog, log07, {name: "probe_raw.bin", body: "x"}}, 2,
			maxIngestLargeBody, "payload_too_large"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nonces := newFakeNonces()
			ingest := &stubIngest{}
			handler := ingestMux(t, keys, nonces, ingest)
			body, contentType := sizedUpload(t, tc.parts, tc.pad, tc.size)
			if int64(len(body)) != tc.size {
				t.Fatalf("body = %d bytes, want %d", len(body), tc.size)
			}
			recorder := postIngest(t, handler, keys, body, contentType)
			if tc.code == "" {
				if recorder.Code != http.StatusOK || ingest.calls != 1 || nonces.consumeCount() != 1 {
					t.Fatalf("status = %d calls = %d body = %s", recorder.Code, ingest.calls, recorder.Body.String())
				}
				return
			}
			if recorder.Code != http.StatusRequestEntityTooLarge || errorCode(t, recorder) != tc.code {
				t.Fatalf("status = %d body = %s, want 413 %s", recorder.Code, recorder.Body.String(), tc.code)
			}
			if ingest.calls != 0 || nonces.consumeCount() != 0 {
				t.Fatalf("rejected upload reached the service (%d) or the nonce (%d)", ingest.calls, nonces.consumeCount())
			}
		})
	}
}

func TestIngestPartCountCeilingIncludesMetadata(t *testing.T) {
	keys := testKeys()
	build := func(raw int) []part {
		parts := []part{{name: "session", body: validSessionJSON}, {name: "catalog", body: validCatalogJSON}}
		for i := range raw {
			parts = append(parts, part{name: fmt.Sprintf("0x%02X_raw.bin", i+1), body: "x"})
		}
		return parts
	}
	for _, tc := range []struct {
		name   string
		raw    int
		status int
	}{
		{"forty parts", maxIngestParts - 2, http.StatusOK},
		{"forty one parts", maxIngestParts - 1, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nonces := newFakeNonces()
			ingest := &stubIngest{}
			handler := ingestMux(t, keys, nonces, ingest)
			body, contentType := buildUpload(t, build(tc.raw))
			recorder := postIngest(t, handler, keys, body, contentType)
			if recorder.Code != tc.status {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if tc.status != http.StatusOK && (ingest.calls != 0 || nonces.consumeCount() != 0) {
				t.Fatal("rejected upload reached the service or the nonce")
			}
		})
	}
}

// A large type is split on page boundaries across uploads, each under the cap.
func TestIngestSplitPagesFitSeparateUploads(t *testing.T) {
	keys := testKeys()
	ingest := &stubIngest{}
	handler := ingestMux(t, keys, newFakeNonces(), ingest)
	page := strings.Repeat("a", int(maxIngestBody)/2)
	for range 2 {
		body, contentType := buildUpload(t, []part{
			{name: "session", body: validSessionJSON},
			{name: "catalog", body: validCatalogJSON},
			{name: "0x4C_raw.bin", body: page},
		})
		if recorder := postIngest(t, handler, keys, body, contentType); recorder.Code != http.StatusOK {
			t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
		}
	}
	if ingest.calls != 2 {
		t.Fatalf("service calls = %d, want 2", ingest.calls)
	}
}

func TestIngestOversizePartStoresNothing(t *testing.T) {
	keys := testKeys()
	st := testStore(t)
	handler := realIngestMux(t, keys, st)

	body, contentType := buildUpload(t, []part{
		{name: "session", body: validSessionJSON},
		{name: "catalog", body: validCatalogJSON},
		{name: "0x4C_raw.bin", body: strings.Repeat("a", int(maxIngestPart)+1)},
	})
	recorder := postIngest(t, handler, keys, body, contentType)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if code := errorCode(t, recorder); code != "payload_too_large" {
		t.Fatalf("code = %q, want payload_too_large", code)
	}
	if n := tableCount(t, st, "raw_blobs"); n != 0 {
		t.Fatalf("raw_blobs rows = %d after an oversized part", n)
	}
	if n := tableCount(t, st, "sync_sessions"); n != 0 {
		t.Fatalf("sync_sessions rows = %d after an oversized part", n)
	}
}

func TestIngestNormalizesEmptyWarnings(t *testing.T) {
	keys := testKeys()
	ingest := &stubIngest{result: ingest.Result{
		SessionID: "session-1",
		Complete:  true,
		Types: map[string]ingest.TypeResult{
			"0x26": {Status: "raw_only", Rows: 0, Dropped: 13, Warnings: nil},
		},
		Warnings: nil,
	}}
	handler := ingestMux(t, keys, newFakeNonces(), ingest)
	body, contentType := validUpload(t)
	recorder := postIngest(t, handler, keys, body, contentType)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	var response struct {
		Warnings []string `json:"warnings"`
		Types    map[string]struct {
			Warnings    []string `json:"warnings"`
			DataThrough *string  `json:"dataThrough"`
		} `json:"types"`
	}
	decodeJSON(t, recorder, &response)
	if response.Warnings == nil {
		t.Fatalf("warnings serialized as null: %s", recorder.Body.String())
	}
	entry, ok := response.Types["0x26"]
	if !ok {
		t.Fatalf("0x26 missing from the response: %s", recorder.Body.String())
	}
	if entry.Warnings == nil {
		t.Fatalf("type warnings serialized as null: %s", recorder.Body.String())
	}
	if entry.DataThrough != nil {
		t.Fatalf("dataThrough = %v, want null for raw_only", *entry.DataThrough)
	}
}

func TestIngestStructuralFailures(t *testing.T) {
	keys := testKeys()
	session := part{name: "session", filename: "session.json", body: validSessionJSON}
	catalog := part{name: "catalog", filename: "catalog.json", body: validCatalogJSON}
	raw := part{name: "0x01_raw.bin", filename: "0x01_raw.bin", body: "raw-bytes"}

	cases := []struct {
		name   string
		parts  []part
		codes  []string
		status int
	}{
		{"missing catalog", []part{session, raw}, []string{"invalid_body"}, http.StatusBadRequest},
		{"missing session", []part{catalog, raw}, []string{"invalid_body"}, http.StatusBadRequest},
		{"duplicate session", []part{session, session, catalog, raw}, []string{"invalid_body"}, http.StatusBadRequest},
		{"duplicate code", []part{session, catalog, raw, raw}, []string{"invalid_body"}, http.StatusBadRequest},
		{"unknown part", []part{session, catalog, raw, {name: "attachment", body: "x"}},
			[]string{"unknown_part"}, http.StatusBadRequest},
		{"non-hex key", []part{session, catalog, {name: "foo_raw.bin", body: "x"}},
			[]string{"unknown_part"}, http.StatusBadRequest},
		{"short key", []part{session, catalog, {name: "0x5_raw.bin", body: "x"}},
			[]string{"unknown_part"}, http.StatusBadRequest},
		{"lowercase hex", []part{session, catalog, {name: "0x5a_raw.bin", body: "x"}},
			[]string{"unknown_part"}, http.StatusBadRequest},
		{"lowercase type", []part{session, catalog, {name: "0x0d_raw.bin", body: "x"}},
			[]string{"unknown_part"}, http.StatusBadRequest},
		{"missing suffix", []part{session, catalog, {name: "ch0049_08.bin", body: "x"}},
			[]string{"unknown_part"}, http.StatusBadRequest},
		{"no raw files", []part{session, catalog}, []string{"empty_upload"}, http.StatusBadRequest},
		{"empty raw file", []part{session, catalog, {name: "0x01_raw.bin", body: ""}},
			[]string{"empty_upload"}, http.StatusBadRequest},
		{"nested multipart", []part{session, catalog, raw, {
			name: "0x46_raw.bin", body: "x",
			headers: map[string]string{"Content-Type": "multipart/mixed; boundary=nested"},
		}}, []string{"invalid_body"}, http.StatusBadRequest},
		{"encoded part", []part{session, catalog, raw, {
			name: "0x46_raw.bin", body: "x",
			headers: map[string]string{"Content-Transfer-Encoding": "base64"},
		}}, []string{"invalid_body"}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nonces := newFakeNonces()
			ingest := &stubIngest{}
			handler := ingestMux(t, keys, nonces, ingest)
			body, contentType := buildUpload(t, tc.parts)
			recorder := postIngest(t, handler, keys, body, contentType)
			if recorder.Code != tc.status {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if code := errorCode(t, recorder); code != tc.codes[0] {
				t.Fatalf("code = %q, want %q", code, tc.codes[0])
			}
			if ingest.calls != 0 {
				t.Fatalf("service called %d times", ingest.calls)
			}
			if nonces.consumeCount() != 0 {
				t.Fatalf("structural failure consumed a nonce")
			}
		})
	}
}

func TestIngestSessionSemantics(t *testing.T) {
	keys := testKeys()
	cases := map[string]string{
		"garbage endedAt": `{"sessionId":"s-1","startedAt":"2026-10-01T00:00:00Z",` +
			`"endedAt":"tomorrow","deviceMac":"02:00:00:00:00:01"}`,
		"ended before started": `{"sessionId":"s-1","startedAt":"2026-10-01T02:00:00Z",` +
			`"endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01"}`,
		"naive timestamp": `{"sessionId":"s-1","startedAt":"2026-10-01T00:00:00",` +
			`"endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01"}`,
		"lowercase mac": `{"sessionId":"s-1","startedAt":"2026-10-01T00:00:00Z",` +
			`"endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:0a"}`,
		"battery high": `{"sessionId":"s-1","startedAt":"2026-10-01T00:00:00Z",` +
			`"endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01","batteryPercent":101}`,
		"battery fraction": `{"sessionId":"s-1","startedAt":"2026-10-01T00:00:00Z",` +
			`"endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01","batteryPercent":50.5}`,
		"empty session id": `{"sessionId":"","startedAt":"2026-10-01T00:00:00Z",` +
			`"endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01"}`,
		"long session id": `{"sessionId":"` + strings.Repeat("s", 65) + `","startedAt":"2026-10-01T00:00:00Z",` +
			`"endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01"}`,
	}
	for name, sessionJSON := range cases {
		t.Run(name, func(t *testing.T) {
			nonces := newFakeNonces()
			ingest := &stubIngest{}
			handler := ingestMux(t, keys, nonces, ingest)
			body, contentType := buildUpload(t, []part{
				{name: "session", filename: "session.json", body: sessionJSON},
				{name: "catalog", filename: "catalog.json", body: validCatalogJSON},
				{name: "0x01_raw.bin", filename: "0x01_raw.bin", body: "raw-bytes"},
			})
			recorder := postIngest(t, handler, keys, body, contentType)
			if recorder.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if code := errorCode(t, recorder); code != "invalid_session" {
				t.Fatalf("code = %q", code)
			}
			if ingest.calls != 0 {
				t.Fatalf("service called %d times", ingest.calls)
			}
			if nonces.consumeCount() != 1 {
				t.Fatalf("semantic failure consumed %d nonces, want 1", nonces.consumeCount())
			}
		})
	}
}

func TestIngestMalformedSessionJSONIs400(t *testing.T) {
	keys := testKeys()
	cases := map[string]string{
		"not json":       `{`,
		"missing ended":  `{"sessionId":"s-1","startedAt":"2026-10-01T00:00:00Z","deviceMac":"02:00:00:00:00:01"}`,
		"unknown field":  `{"sessionId":"s-1","startedAt":"2026-10-01T00:00:00Z","endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01","extra":1}`,
		"wrong id type":  `{"sessionId":7,"startedAt":"2026-10-01T00:00:00Z","endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01"}`,
		"battery string": `{"sessionId":"s-1","startedAt":"2026-10-01T00:00:00Z","endedAt":"2026-10-01T01:00:00Z","deviceMac":"02:00:00:00:00:01","batteryPercent":"80"}`,
	}
	for name, sessionJSON := range cases {
		t.Run(name, func(t *testing.T) {
			nonces := newFakeNonces()
			ingest := &stubIngest{}
			handler := ingestMux(t, keys, nonces, ingest)
			body, contentType := buildUpload(t, []part{
				{name: "session", body: sessionJSON},
				{name: "catalog", body: validCatalogJSON},
				{name: "0x01_raw.bin", body: "raw-bytes"},
			})
			recorder := postIngest(t, handler, keys, body, contentType)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if code := errorCode(t, recorder); code != "invalid_body" {
				t.Fatalf("code = %q", code)
			}
			if ingest.calls != 0 || nonces.consumeCount() != 0 {
				t.Fatalf("malformed session reached the service or the nonce")
			}
		})
	}
}

func TestIngestServiceErrorMapping(t *testing.T) {
	keys := testKeys()
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"session conflict", store.ErrSessionConflict, http.StatusConflict, "session_conflict"},
		{"invalid catalog", &parse.ParseError{Code: parse.ErrCodeInvalidCatalog},
			http.StatusUnprocessableEntity, "invalid_catalog"},
		{"invalid window", &parse.ParseError{Code: parse.ErrCodeInvalidWindow},
			http.StatusUnprocessableEntity, "invalid_session"},
		{"invalid framing", &parse.ParseError{Code: parse.ErrCodeInvalidFraming, TypeCode: "0x01"},
			http.StatusUnprocessableEntity, "invalid_type"},
		{"unsupported version", &parse.ParseError{Code: parse.ErrCodeUnsupportedVersion},
			http.StatusUnprocessableEntity, "invalid_type"},
		{"invalid row", &store.InvalidRowError{Table: "sync_sessions"},
			http.StatusUnprocessableEntity, "invalid_session"},
		{"deadline", context.DeadlineExceeded, http.StatusServiceUnavailable, "request_timeout"},
		{"canceled", context.Canceled, http.StatusServiceUnavailable, "request_timeout"},
		{"other", errors.New("boom"), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ingest := &stubIngest{err: tc.err}
			handler := ingestMux(t, keys, newFakeNonces(), ingest)
			body, contentType := validUpload(t)
			recorder := postIngest(t, handler, keys, body, contentType)
			if recorder.Code != tc.status {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if code := errorCode(t, recorder); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
		})
	}
}

func TestIngestOversizeIs413(t *testing.T) {
	keys := testKeys()
	nonces := newFakeNonces()
	ingest := &stubIngest{}
	handler := ingestMux(t, keys, nonces, ingest)
	body := bytes.Repeat([]byte("a"), int(maxIngestBody)+1)

	recorder := postIngest(t, handler, keys, body, "multipart/form-data; boundary="+testBoundary)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", recorder.Code)
	}
	if code := errorCode(t, recorder); code != "payload_too_large" {
		t.Fatalf("code = %q", code)
	}
	if ingest.calls != 0 || nonces.consumeCount() != 0 {
		t.Fatal("oversize request reached the service or the nonce")
	}
}

func TestIngestRejectedTypeReturns200AndKeepsRawBlobs(t *testing.T) {
	st := testStore(t)
	keys := testKeys()
	run := func(ctx context.Context, meta store.SessionMeta, catalog []byte,
		blobs map[string][]byte) (ingest.Result, error) {
		return ingest.Run(ctx, st, meta, catalog, blobs)
	}
	mux := newMux(st, testConfig(keys), run, (&stubProfile{}).update, newFakeNonces())

	at := time.Date(2026, 10, 1, 0, 30, 0, 0, time.UTC)
	respiration := make([]byte, 8)
	binary.LittleEndian.PutUint32(respiration, uint32(at.Unix()))
	respiration[4], respiration[5] = 22, 15

	body, contentType := buildUpload(t, []part{
		{name: "session", filename: "session.json", body: validSessionJSON},
		{name: "catalog", filename: "catalog.json", body: validCatalogJSON},
		{name: "0x38_raw.bin", filename: "0x38_raw.bin", body: string(respiration)},
		{name: "0x49_raw.bin", filename: "0x49_raw.bin", body: "\x01\x02\x03"},
	})
	recorder := postIngest(t, mux, keys, body, contentType)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s, want 200", recorder.Code, recorder.Body.String())
	}

	var response struct {
		Complete bool     `json:"complete"`
		Warnings []string `json:"warnings"`
		Types    map[string]struct {
			Status   string   `json:"status"`
			Rows     int      `json:"rows"`
			Dropped  *int     `json:"dropped"`
			Warnings []string `json:"warnings"`
		} `json:"types"`
	}
	decodeJSON(t, recorder, &response)
	if response.Complete {
		t.Fatalf("complete = true with a rejected type: %s", recorder.Body.String())
	}
	if got := response.Types["0x38"]; got.Status != "accepted" || got.Rows != 1 {
		t.Fatalf("0x38 = %+v, want one accepted row", got)
	}
	const warning = "type_rejected key=0x49 reason=invalid_framing offset=0"
	rejected := response.Types["0x49"]
	if rejected.Status != "partial" || rejected.Rows != 0 || rejected.Dropped == nil || *rejected.Dropped != 0 {
		t.Fatalf("0x49 = %+v, want partial with a numeric dropped of 0", rejected)
	}
	if len(rejected.Warnings) != 1 || rejected.Warnings[0] != warning {
		t.Fatalf("0x49 warnings = %v, want %q", rejected.Warnings, warning)
	}
	if len(response.Warnings) != 1 || response.Warnings[0] != warning {
		t.Fatalf("response warnings = %v, want %q", response.Warnings, warning)
	}
	for code, got := range response.Types {
		if got.Status != "accepted" && got.Status != "partial" && got.Status != "raw_only" {
			t.Fatalf("%s status = %q, want one of the three wire statuses", code, got.Status)
		}
	}
	for _, code := range []string{"0x38", "0x49"} {
		if count := countRawBlobs(t, st, code); count != 1 {
			t.Fatalf("raw_blobs %s = %d, want the submitted part stored", code, count)
		}
	}
}

func countRawBlobs(t *testing.T, st *store.Store, code string) int {
	t.Helper()
	dsn, ok := testDSNs.Load(st)
	if !ok {
		t.Fatal("countRawBlobs: store was not opened by testStore")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn.(string))
	if err != nil {
		t.Fatalf("countRawBlobs connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var total int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM raw_blobs WHERE type_code = $1`, code).Scan(&total); err != nil {
		t.Fatalf("countRawBlobs: %v", err)
	}
	return total
}
