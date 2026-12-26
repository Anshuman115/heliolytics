package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/config"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
	"github.com/jackc/pgx/v5"
)

func testConfig() config.Config {
	return config.Config{
		RateLimitPerMin:          1000,
		RateLimitPerDevicePerMin: 1000,
		RequestTimeout:           5 * time.Second,
		MaxConcurrentBodyReads:   2,
	}
}

// fakeDevices knows one device per client, so routes can be tested without a
// database. authorize signs a request in as one of them.
type fakeDevices struct{ err error }

var testDevices = map[auth.Client]auth.Device{
	auth.ClientApp:       {ID: 1, Client: auth.ClientApp},
	auth.ClientDashboard: {ID: 2, Client: auth.ClientDashboard},
	auth.ClientMCP:       {ID: 3, Client: auth.ClientMCP},
}

func (f fakeDevices) FindDevice(_ context.Context, token auth.TokenHash) (auth.Device, bool, error) {
	if f.err != nil {
		return auth.Device{}, false, f.err
	}
	for client, device := range testDevices {
		if token == sha256.Sum256([]byte(testToken(client))) {
			return device, true, nil
		}
	}
	return auth.Device{}, false, nil
}

func testToken(client auth.Client) string {
	return "hlt_" + (string(client) + strings.Repeat("-", 43))[:43]
}

func authorize(req *http.Request, client auth.Client) {
	req.Header.Set("Authorization", "Bearer "+testToken(client))
}

func offlineStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.New(context.Background(),
		"postgres://heliolytics:heliolytics@127.0.0.1:1/heliolytics_test?sslmode=disable")
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	t.Cleanup(st.Close)
	return st
}

// testDSNs maps each test store to its database for test-only SQL.
var testDSNs sync.Map

func testStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := testutil.NewDB(t)
	st, err := store.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	t.Cleanup(st.Close)
	testDSNs.Store(st, dsn)
	return st
}

func testDB(t *testing.T, st *store.Store) *pgx.Conn {
	t.Helper()
	dsn, ok := testDSNs.Load(st)
	if !ok {
		t.Fatal("testDB: store was not opened by testStore")
	}
	conn, err := pgx.Connect(context.Background(), dsn.(string))
	if err != nil {
		t.Fatalf("testDB connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func rawBlobHashes(t *testing.T, st *store.Store, sessionID string) map[string]string {
	t.Helper()
	conn := testDB(t, st)
	rows, err := conn.Query(context.Background(),
		"SELECT type_code, encode(sha256, 'hex') FROM raw_blobs WHERE session_id = $1", sessionID)
	if err != nil {
		t.Fatalf("raw_blobs query: %v", err)
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var code, sum string
		if err := rows.Scan(&code, &sum); err != nil {
			t.Fatalf("raw_blobs scan: %v", err)
		}
		out[code] = sum
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("raw_blobs rows: %v", err)
	}
	return out
}

func tableCount(t *testing.T, st *store.Store, table string) int {
	t.Helper()
	conn := testDB(t, st)
	var n int
	if err := conn.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func seed(t *testing.T, st *store.Store, statement string, args ...any) {
	t.Helper()
	dsn, ok := testDSNs.Load(st)
	if !ok {
		t.Fatal("seed: store was not opened by testStore")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn.(string))
	if err != nil {
		t.Fatalf("seed connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, statement, args...); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

type stubIngest struct {
	calls   int
	meta    store.SessionMeta
	catalog []byte
	blobs   map[string][]byte
	result  ingest.Result
	err     error
}

func (s *stubIngest) run(ctx context.Context, meta store.SessionMeta,
	catalog []byte, blobs map[string][]byte) (ingest.Result, error) {
	s.calls++
	s.meta, s.catalog, s.blobs = meta, catalog, blobs
	return s.result, s.err
}

type stubProfile struct {
	calls int
	patch store.ProfilePatch
	err   error
}

func (s *stubProfile) update(ctx context.Context, patch store.ProfilePatch) error {
	s.calls++
	s.patch = patch
	return s.err
}

func serve(handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}

func decodeJSON(t *testing.T, recorder *httptest.ResponseRecorder, target any) {
	t.Helper()
	if err := json.Unmarshal(recorder.Body.Bytes(), target); err != nil {
		t.Fatalf("decode body %q: %v", recorder.Body.String(), err)
	}
}

func errorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	decodeJSON(t, recorder, &envelope)
	return envelope.Error.Code
}

func errorMessage(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	decodeJSON(t, recorder, &envelope)
	return envelope.Error.Message
}
