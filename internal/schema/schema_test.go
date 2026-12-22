package schema_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/schema"
	"github.com/Anshuman115/heliolytics/internal/testutil"
	"github.com/jackc/pgx/v5"
)

func connect(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func TestMigrateAppliesEachFileOnce(t *testing.T) {
	conn := connect(t, testutil.NewDB(t))
	if applied, err := schema.Migrate(t.Context(), conn); err != nil || applied != 0 {
		t.Fatalf("second run: applied=%d err=%v", applied, err)
	}
}

func TestMigrateRefusesANewerDatabase(t *testing.T) {
	conn := connect(t, testutil.NewDB(t))
	if _, err := conn.Exec(t.Context(), "INSERT INTO schema_versions (version) VALUES (9999)"); err != nil {
		t.Fatal(err)
	}
	if _, err := schema.Migrate(t.Context(), conn); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Fatalf("err = %v", err)
	}
}
