package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/config"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestIngestNonStringCatalogSessionIDIs422(t *testing.T) {
	st := testStore(t)
	keys := testKeys()
	run := func(ctx context.Context, meta store.SessionMeta, catalog []byte,
		blobs map[string][]byte) (ingest.Result, error) {
		return ingest.Run(ctx, st, meta, catalog, blobs)
	}
	mux := newMux(st, testConfig(keys), run, (&stubProfile{}).update, newFakeNonces())
	pai := make([]byte, 102)
	pai[0], pai[5] = 0x05, 22
	upload := func(sessionID string) *httptest.ResponseRecorder {
		body, contentType := buildUpload(t, []part{
			{name: "session", filename: "session.json", body: validSessionJSON},
			{name: "catalog", filename: "catalog.json", body: `{"sessionId":` + sessionID + `,"chunked":[]}`},
			{name: "0x0D_raw.bin", filename: "0x0D_raw.bin", body: string(pai)},
		})
		return postIngest(t, mux, keys, body, contentType)
	}

	recorder := upload(`1`)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d body = %s, want 422", recorder.Code, recorder.Body.String())
	}
	if code := errorCode(t, recorder); code != "invalid_catalog" {
		t.Fatalf("code = %q, want invalid_catalog", code)
	}
	if n := countSessions(t, st); n != 0 {
		t.Fatalf("stored sessions = %d, want 0", n)
	}
	if recorder := upload(`"session-1"`); recorder.Code != http.StatusOK {
		t.Fatalf("string sessionId status = %d body = %s, want 200", recorder.Code, recorder.Body.String())
	}
}

func TestZeroLimitsMuxServesHealth(t *testing.T) {
	cfg := config.Config{Keys: testKeys()}
	mux := newMux(offlineStore(t), cfg, (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	recorder := serve(mux, httptest.NewRequest(http.MethodGet, "/health", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s, want 200", recorder.Code, recorder.Body.String())
	}
}

func countSessions(t *testing.T, st *store.Store) int {
	t.Helper()
	dsn, ok := testDSNs.Load(st)
	if !ok {
		t.Fatal("countSessions: store was not opened by testStore")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn.(string))
	if err != nil {
		t.Fatalf("countSessions connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var n int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM sync_sessions").Scan(&n); err != nil {
		t.Fatalf("countSessions: %v", err)
	}
	return n
}
