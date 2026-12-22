# Learn Go through Heliolytics

This guide explains the Go that this backend uses. It does not cover the whole language.

## 1. Packages group related files

`package api` at the top of a file puts the file in the API package. Files in one directory share their package-level declarations. `metricsHandler` is declared in `metrics_common.go`, and `metrics_days.go` uses it without an import.

An `import` brings in another package, such as `net/http`. `go.mod` records the module path, the Go version and the dependencies. `go.sum` records the checksums of the dependencies. It holds no source code.

## 2. Variables and function calls

This line is from `internal/api/metrics_days.go`:

```go
rows, err := h.st.ListDays(r.Context(), from, to)
```

`:=` declares new variables inside a function and infers their types. `ListDays` returns two values: the rows and an error. `=` assigns to a variable that already exists. `h.st` is the handler's store. `from` and `to` are date strings.

```go
if err != nil {
    return
}
```

`nil` means "no value" for the types that allow it. A nil error means that the call reported no failure. Go returns errors as values and does not throw exceptions. The real handler writes an HTTP error before it returns. This snippet shows only the syntax.

## 3. Structs describe data

This is a shortened copy of `store.DayMetric` in `internal/store/metrics_list.go`:

```go
type DayMetric struct {
    DayKey string   `json:"dayKey"`
    Steps  *int     `json:"steps"`
    AvgHr  *float64 `json:"avgHr"`
}
```

The real struct has many more fields. A `struct` groups named fields. The text in backticks is a field tag. It tells the JSON encoder which key to write. An identifier that starts with an uppercase letter is exported (visible outside its package). A lowercase identifier is private to its package. The standard JSON encoder writes only exported fields.

`*int` is a pointer to an integer. Here it holds an optional metric. `nil` means the metric is missing, and a pointer to zero means a measured zero. The model has no `omitempty`, so the encoder writes a nil pointer as `null` and every key always appears.

## 4. Methods attach behavior to a type

```go
func (h *metricsHandler) days(w http.ResponseWriter, r *http.Request)
```

`(h *metricsHandler)` is the receiver. Inside the method, `h` is that handler. The receiver is a pointer, so the method uses the existing handler and does not copy the struct. Go has no classes and no inheritance.

In a type, `*T` means "pointer to T". In an expression, `&value` takes an address and `*pointer` reads the value at that address. The Go runtime frees memory that is no longer used, so this code never frees memory by hand.

## 5. Collections

- `[]DayMetric` is a slice of daily records. A slice is a list backed by an array.
- `map[string][]byte` maps a type code to its raw bytes. The ingest path uses it for uploaded blobs.
- `make([]dayMetric, 0, len(rows))` makes an empty slice with room for the results.
- `append(out, item)` returns a slice with the item added. Assign the result.
- `for _, row := range rows` visits each row. `_` discards the index.

A map is good for lookup, but Go does not define the order of map iteration. A slice keeps its order. `metrics_days.go` sorts the output by `DayKey` so that the chart order is fixed.

## 6. Interfaces describe required behavior

An interface lists the methods that a value must have. `internal/middleware/hmac.go` defines one:

```go
type NonceStore interface {
	ConsumeNonce(ctx context.Context, kid, nonce string, expiresAt time.Time) (bool, error)
}
```

The guard stores a `NonceStore` and calls `ConsumeNonce`. It does not know about PostgreSQL. `*store.Store` has a `ConsumeNonce` method with this signature, so it satisfies the interface. Go needs no `implements` keyword for this. `api.NewMux` passes the store as the nonce store. The API tests pass a small in-memory fake instead.

## 7. Cleanup, cancellation and concurrency

`defer st.Close()` runs `st.Close()` when the current function returns. It does not close the pool at once. Deferred calls run in reverse order. A `defer` inside a loop also waits for the end of the function.

`r.Context()` carries the request cancellation to the database calls. A context does not start background work. See the [context reference](https://pkg.go.dev/context).

`go func() { ... }()` starts a goroutine (a function that runs concurrently). In `cmd/server/main.go`, `signal.NotifyContext` turns SIGINT and SIGTERM into a cancelled context. `serve` opens the listener. It runs `srv.Serve` in one goroutine and the nonce purge loop in a second goroutine, then waits. When the context is cancelled, `serve` calls `srv.Shutdown` with a 30-second timeout. It waits for the purge loop to stop, then returns, and the deferred `st.Close()` closes the pool. Each failure comes back as a return value, so no goroutine calls `log.Fatal`.

## 8. Errors and tools

`fmt.Errorf("rebuild %s identity: %w", role, err)` in `internal/rebuild/rebuild.go` adds context to an error. The `%w` verb keeps the original error, so `errors.Is` and `errors.As` can still find it. `return nil, err` returns no result and a failure. Check the error before you use the result. A panic is not the normal path for a request error.

`gofmt` formats code. `go test` runs tests. `go vet` reports suspicious code. `sqlc generate` writes Go code from the SQL files in `sql/queries`.

Next: [follow one request](go-request-walkthrough.md).
For language practice: [A Tour of Go](https://go.dev/tour/).
