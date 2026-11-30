# Follow one Go request

Read [Go basics](go-basics.md) first.

The dates in the request example are examples only. They do not come from a real account.

## 1. Startup provides dependencies

In `cmd/server/main.go`, `config.Load` reads the environment once and returns a config and an error. `store.New` creates a pgx connection pool. `newHandler` then passes the store, the config and two callbacks to the API:

```go
func newHandler(st *store.Store, cfg config.Config) http.Handler {
	return api.NewMux(st, cfg,
		func(ctx context.Context, meta store.SessionMeta, catalog []byte,
			blobs map[string][]byte) (ingest.Result, error) {
			return ingest.Run(ctx, st, meta, catalog, blobs)
		},
		func(ctx context.Context, profile *store.Profile) error {
			return ingest.UpdateProfile(ctx, st, profile)
		},
	)
}
```

This is dependency injection with plain function values. The API package never opens a database and never calls the ingest package directly. It calls the two callbacks that it receives. `api.NewMux` panics when the store or a callback is nil, so a server with a missing dependency fails at startup.

## 2. A route selects the handler

`internal/api/routes.go` holds one table. The key is the escaped path, then the method:

```go
"/api/daily-metrics": {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.days)}},
```

The router runs before authentication. An unknown path gets a JSON 404 `not_found`. A known path with another method gets a JSON 405 `method_not_allowed` and an `Allow` header. The code uses no `ServeMux`, so the router does not redirect `/api/daily-metrics/` to the real path.

The request looks like this:

```text
GET /api/daily-metrics?from=2026-09-01&to=2026-09-01
X-Heliolytics-Auth: phone.<ts>.<nonce>.<mac>
X-Heliolytics-Content-SHA256: e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
```

The query after `?` supplies the parameters. It is not part of the path. A handler reads the request (`r`) and writes the response (`w`). See the [HTTP package](https://pkg.go.dev/net/http).

## 3. The handler requests rows

This excerpt is from `internal/api/metrics_days.go`:

```go
from, to, failure := h.rangeBounds(r, maxDailyRangeDays)
if failure != nil {
	middleware.WriteError(w, failure)
	return
}
rows, err := h.st.ListDays(r.Context(), from, to)
if err != nil {
	writeStoreFailure(w, "days", err, "")
	return
}
out := make([]dayMetric, 0, len(rows))
for _, row := range rows {
	out = append(out, dayMetricOf(row))
}
sort.Slice(out, func(i, j int) bool { return out[i].DayKey < out[j].DayKey })
writeJSON(w, http.StatusOK, daysResponse{Days: out})
```

`rangeBounds` reads `from` and `to`, applies the 30-day default and enforces the cap of 366 days. The context comes from the request, so a client that disconnects cancels the query. This handler does not parse blobs, run the detector or compute readiness. It reads stored rows.

`writeStoreFailure` takes a fourth argument, `invalidCode`. When it is set, the function answers a store `InvalidRowError` with 422 and that code. The days route passes `""`, so an invalid row is a 500 here. A cancelled or expired context gets 503 `request_timeout`.

`dayMetricOf` rounds the averages and copies each field into the API model. `daysResponse` gives the JSON its `days` key. `writeJSON` sets the content type and the status, then encodes the value.

## 4. The store converts database types

`ListDays` in `internal/store/metrics_list.go` turns the date strings into PostgreSQL dates. It calls the generated `db.ListDailyMetrics` and maps each row to `store.DayMetric`. The SQL source is `sql/queries/daily_metrics.sql`:

```sql
-- name: ListDailyMetrics :many
SELECT day_key, steps, avg_hr, resting_hr, hrv_rmssd_ms, resp_rate, spo2_avg,
       spo2_min, spo2_sleep_avg, spo2_sleep_min, spo2_n, stress_avg,
       skin_temp_night_c, skin_temp_dev_c, sleep_score, sleep_mins,
       sleep_deep_mins, sleep_rem_mins, sleep_light_mins, sleep_wake_mins,
       time_in_bed_mins, sleep_efficiency_pct, nap_count, workout_count,
       auto_activity_count, workout_calories, trimp, pai_score, readiness,
       readiness_components, updated_at
FROM daily_metrics
WHERE day_key >= sqlc.arg(from_day) AND day_key <= sqlc.arg(to_day)
ORDER BY day_key ASC;
```

sqlc turns each `sqlc.arg` name into a Go parameter. The query sends both ends of the range as parameters, never as pasted text, and both ends are inclusive. sqlc writes the Go code under `internal/store/db`. Edit the SQL, not the generated files.

The row mapping decides nullability. A nullable column becomes a Go pointer, and nil means that the metric is missing. The store copies the stored readiness score and its `readiness_components` as they are. It derives `readinessStatus` from the components and `readinessBand` from the score. It does not compute the score again.

## 5. JSON returns to the client

The response has a `days` list. Each day has `dayKey`, `steps`, the other metric keys and `updatedAt`. Every key is present. A missing metric is `null` and a measured zero is `0`. The client must keep these two states apart.

A `daily_metrics` row exists only while a canonical row supports that day. An empty list means that no supported day is in the range. An empty list is not a request error, and the client must not treat it as one.

## 6. A write uses a different path

`POST /api/ingest` reads a multipart body. The guard runs `ingestHandler.prepare` before it consumes the nonce. The handler then calls the injected callback, which is `ingest.Run`. `ingest.Run` does this inside one transaction:

1. It takes the canonical lock.
2. It parses the catalog, then every submitted type.
3. It writes the session and its raw bytes.
4. It writes the typed rows and reconciles the sleep and workout candidates.
5. It refreshes the coverage watermarks.
6. It runs the daily rollups when a canonical value changed.

A transaction commits all of its changes or none of them. If the rollup fails, the session, the raw bytes, the samples and the coverage roll back too. A failed upload leaves no partial state. An upsert inserts a row, or updates the row that has the same key.

## Contract checks

**Where do you change a JSON name?** Change the field tag in the API model, then change both client contracts. A new Go field name alone does not change the JSON key.

**Where do you change the date query?** Change `sql/queries/daily_metrics.sql`, run `sqlc generate`, then update the store code that calls it.

**Does a chart change repair a wrong parsed timestamp?** No. Trace the timestamp through the catalog anchor, the parser, the stored row and the API before you change display code.

Next: [storage](storage-and-schema.md), [readiness](readiness-score.md), [ingest](ingest-and-parsing.md).
