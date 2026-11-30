package integration

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/rebuild"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
	"github.com/Anshuman115/heliolytics/internal/testutil/disposable"
)

func openStore(t *testing.T, dsn string) *store.Store {
	t.Helper()
	db, err := store.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	t.Cleanup(db.Close)
	return db
}

func testLogger(t *testing.T) func(string) {
	t.Helper()
	return func(message string) { t.Log(message) }
}

func scopeFor(t *testing.T, dsn string) rebuild.Database {
	t.Helper()
	containerID := os.Getenv("HELIOLYTICS_TEST_DB_CONTAINER_ID")
	wantImage := os.Getenv("HELIOLYTICS_TEST_DB_IMAGE")
	if containerID == "" || wantImage == "" {
		t.Fatal("the disposable database identity is not exported")
	}
	inspected, err := disposable.Inspect(t.Context(), containerID, dsn, wantImage)
	if err != nil {
		t.Fatalf("disposable.Inspect: %v", err)
	}

	db := openStore(t, dsn)
	identity, err := db.Identity(t.Context())
	if err != nil {
		t.Fatalf("store.Identity: %v", err)
	}
	return rebuild.Database{Database: inspected, Identity: identity}
}

func seedSource(t *testing.T, source *stack) {
	t.Helper()
	source.uploadOK(t, realSession(t), realCatalog(t), realBlobs(t))
	profile := []byte(`{"name":null,"birthDate":"1991-02-03","sex":"male","heightCm":176.0,"weightKg":70.0}`)
	recorder := source.serve(source.newRequest(t, phoneKid, "PUT", "/api/profile", "",
		profile, "application/json"))
	if recorder.Code != 204 {
		t.Fatalf("source profile status %d: %s", recorder.Code, recorder.Body.String())
	}
}

func execute(t *testing.T, s *stack, statement string) {
	t.Helper()
	if _, err := s.sql.Exec(context.Background(), statement); err != nil {
		t.Fatalf("execute %q: %v", statement, err)
	}
}

func TestRebuildReplaysIntoFreshTarget(t *testing.T) {
	sourceDSN := testutil.NewDB(t)
	sourceStore := openStore(t, sourceDSN)
	source := stackOn(t, sourceStore, sourceDSN)
	seedSource(t, source)
	sourceCounts := source.tabulated(t)
	sourceDaily := source.dailyRows(t)

	targetDSN := testutil.NewDB(t)
	targetStore := openStore(t, targetDSN)
	target := stackOn(t, targetStore, targetDSN)

	scope := rebuild.Scope{
		Source: scopeFor(t, sourceDSN),
		Target: scopeFor(t, targetDSN),
	}
	if scope.Source.Identity == scope.Target.Identity {
		t.Fatalf("two fresh databases share one identity: %+v", scope.Source.Identity)
	}
	if err := rebuild.All(t.Context(), sourceStore, targetStore, scope, testLogger(t)); err != nil {
		t.Fatalf("rebuild.All: %v", err)
	}

	for table, want := range sourceCounts {
		if table == "auth_nonces" {
			continue
		}
		if got := target.count(t, table); got != want {
			t.Fatalf("%s = %d on the target, want %d", table, got, want)
		}
	}
	if nonces := target.count(t, "auth_nonces"); nonces != 0 {
		t.Fatalf("target auth_nonces = %d, want 0", nonces)
	}

	if got, want := target.dailyRows(t), sourceDaily; got != want {
		t.Fatalf("target daily_metrics differ from the source:\n got %s\nwant %s", got, want)
	}

	stored, err := targetStore.GetProfile(t.Context())
	if err != nil {
		t.Fatalf("target profile: %v", err)
	}
	if stored.BirthDate == nil {
		t.Fatal("target birthDate is null")
	}
	if year, month, day := stored.BirthDate.Date(); year != 1991 || month != time.February || day != 3 {
		t.Fatalf("target birthDate = %v, want 1991-02-03", stored.BirthDate)
	}
	if stored.Sex == nil || *stored.Sex != "male" {
		t.Fatalf("target sex = %v", stored.Sex)
	}

	after := source.tabulated(t)
	for table, want := range sourceCounts {
		if got := after[table]; got != want {
			t.Fatalf("source %s changed from %d to %d", table, want, got)
		}
	}
}

func TestRebuildRefusesSameDatabaseAliases(t *testing.T) {
	dsn := testutil.NewDB(t)
	ipv4 := openStore(t, dsn)

	ipv6DSN := strings.Replace(dsn, "127.0.0.1:", "[::1]:", 1)
	if ipv6DSN == dsn {
		t.Fatalf("test DSN %q does not use the IPv4 loopback host", dsn)
	}
	ipv6 := openStore(t, ipv6DSN)

	scope := rebuild.Scope{
		Source: scopeFor(t, dsn),
		Target: scopeFor(t, ipv6DSN),
	}
	if scope.Source.Identity != scope.Target.Identity {
		t.Fatalf("aliases reported different identities: %+v and %+v",
			scope.Source.Identity, scope.Target.Identity)
	}

	err := rebuild.All(t.Context(), ipv4, ipv6, scope, nil)
	if !errors.Is(err, rebuild.ErrSameDatabase) {
		t.Fatalf("err = %v, want rebuild.ErrSameDatabase", err)
	}
	for _, table := range appTables {
		if count := stackOn(t, ipv4, dsn).count(t, table); count != 0 {
			t.Fatalf("%s = %d rows after a refused rebuild", table, count)
		}
	}
}

func TestRebuildRefusesNonEmptyTarget(t *testing.T) {
	sourceDSN := testutil.NewDB(t)
	sourceStore := openStore(t, sourceDSN)
	source := stackOn(t, sourceStore, sourceDSN)
	source.uploadOK(t, realSession(t), realCatalog(t), realBlobs(t))
	sourceCounts := source.tabulated(t)

	targetDSN := testutil.NewDB(t)
	targetStore := openStore(t, targetDSN)
	target := stackOn(t, targetStore, targetDSN)
	minute := time.Date(2026, time.September, 26, 1, 0, 0, 0, time.UTC)
	target.uploadOK(t, sessionPart(t, "target-existing", minute, minute.Add(5*time.Minute)),
		catalogPart(t, catalogEntry{Code: "0x2E", RoundStart: istWallClock(minute)}),
		map[string][]byte{"0x2E": temperatureMinute(3250)})
	targetCounts := target.tabulated(t)

	scope := rebuild.Scope{
		Source: scopeFor(t, sourceDSN),
		Target: scopeFor(t, targetDSN),
	}
	if err := rebuild.All(t.Context(), sourceStore, targetStore, scope, nil); err == nil {
		t.Fatal("rebuild accepted a populated target")
	}

	for table, want := range targetCounts {
		if got := target.count(t, table); got != want {
			t.Fatalf("target %s changed from %d to %d", table, want, got)
		}
	}
	for table, want := range sourceCounts {
		if got := source.count(t, table); got != want {
			t.Fatalf("source %s changed from %d to %d", table, want, got)
		}
	}
}

func TestRebuildLateFailureLeavesTargetEmpty(t *testing.T) {
	sourceDSN := testutil.NewDB(t)
	sourceStore := openStore(t, sourceDSN)
	source := stackOn(t, sourceStore, sourceDSN)
	seedSource(t, source)
	sourceCounts := source.tabulated(t)
	sourceDays := source.dailyKeys(t)

	targetDSN := testutil.NewDB(t)
	targetStore := openStore(t, targetDSN)
	target := stackOn(t, targetStore, targetDSN)

	execute(t, target, `CREATE FUNCTION reject_daily_write() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'injected late failure';
END
$$`)
	execute(t, target, `CREATE TRIGGER reject_daily_write
BEFORE INSERT OR UPDATE ON daily_metrics
FOR EACH ROW EXECUTE FUNCTION reject_daily_write()`)

	scope := rebuild.Scope{
		Source: scopeFor(t, sourceDSN),
		Target: scopeFor(t, targetDSN),
	}
	if err := rebuild.All(t.Context(), sourceStore, targetStore, scope, nil); err == nil {
		t.Fatal("rebuild succeeded despite the injected failure")
	}
	for _, table := range appTables {
		if count := target.count(t, table); count != 0 {
			t.Fatalf("target %s = %d rows after a rolled-back rebuild", table, count)
		}
	}

	execute(t, target, `DROP TRIGGER reject_daily_write ON daily_metrics`)
	execute(t, target, `DROP FUNCTION reject_daily_write()`)

	if err := rebuild.All(t.Context(), sourceStore, targetStore, scope, nil); err != nil {
		t.Fatalf("clean retry: %v", err)
	}
	if days := target.dailyKeys(t); !equalStrings(days, sourceDays) {
		t.Fatalf("retry daily keys = %v, want %v", days, sourceDays)
	}
	after := source.tabulated(t)
	for table, want := range sourceCounts {
		if got := after[table]; got != want {
			t.Fatalf("source %s changed from %d to %d", table, want, got)
		}
	}
}
