# Heliolytics API

Heliolytics is the Go backend of a personal wearable dashboard. It accepts raw band uploads, parses them, stores the results in PostgreSQL with TimescaleDB, and serves the phone and web clients.

## What the service does

- It accepts twelve band data types:
  - activity minutes
  - workout summaries and workout details
  - PAI
  - stress
  - spot SpO2 and sleep SpO2
  - skin temperature
  - respiration
  - continuous heart rate
  - main sleep with naps
  - HRV
- It keeps every accepted raw upload. `cmd/rebuild` can replay the stored bytes into a disposable test database to check a parser change.
- It writes the daily summaries from the canonical stored rows inside the ingest transaction. A day exists only while a stored observation supports it. Unknown metrics stay null, never zero. A losing observation never creates a day.
- It stores the readiness of each IST day with its components and status. A day without enough inputs reports that status and no score.
- It reports coverage for eleven measured type codes. It keeps `0x26` raw only, and `0x26` never counts as SpO2 data.
- It serves one person behind one password. The app can read and write, and the dashboard can only read. There are no user accounts and no third-party AI service.
- It has no historical import. A fresh database gets health and profile data only from the app.

## Install your own server

```sh
curl -fsSL https://github.com/Anshuman115/heliolytics/releases/latest/download/setup.sh | bash
```

You need a Linux machine with Docker. Setup asks for a password and how your phone reaches the server, then prints the address to type in the app. [Self-hosting](docs/features/self-hosting.md) explains the choices, updates and backups.

## Three repositories

| Repository | Responsibility |
|---|---|
| heliolytics-app | Pair with the strap, fetch bytes, upload, show server results |
| heliolytics | Parse bytes, store samples, calculate daily summaries, serve JSON |
| heliolytics-web | Read the API on the Next.js server, then draw charts |

The server owns the parsing and the sync watermarks. The phone does not decode stored health history.

## Read the code

| Document | Read for |
|---|---|
| [Learn Go through this backend](docs/features/go-basics.md) | Language basics with examples from this code |
| [Follow a Go request](docs/features/go-request-walkthrough.md) | Handler, query and JSON response path |
| [Metrics API](docs/features/metrics-api.md) | Routes, parameters and responses |
| [Storage and schema](docs/features/storage-and-schema.md) | Tables, keys, grants and rebuild guard |
| [Ingest and parsing](docs/features/ingest-and-parsing.md) | Upload handling and per-type parsers |
| [Authentication](docs/features/auth-and-security.md) | Sign-in, tokens, rate limits and configuration |
| [Readiness score](docs/features/readiness-score.md) | Inputs, weights and thresholds |
| [Self-hosting](docs/features/self-hosting.md) | Install, reach, update, backup and releases |

## Stack

The module path is `github.com/Anshuman115/heliolytics`. `go.mod` sets Go 1.26.12 and requires pgx/v5 and golang.org/x/crypto. HTTP uses the standard library. PostgreSQL 16 with TimescaleDB 2.30 stores the data. sqlc generates most of the query layer. `selfhost/` holds the installer, the Compose file and the `heliolytics` command.

## Run and verify

These commands need Go 1.26.12. The server also needs a database and the configuration in [Authentication](docs/features/auth-and-security.md).

```sh
go run ./cmd/server
go test -count=1 ./...
go vet ./...
```

`-count=1` turns off the test cache. The database tests need `TEST_DATABASE_URL`, `HELIOLYTICS_TEST_DB_CONTAINER_ID` and `HELIOLYTICS_TEST_DB_IMAGE`. Each test creates its own database and applies the schema. A test fails, and never skips, when a database setting or fixture is missing.

`.github/ci/backend.sh` runs the full CI gate. It needs Docker, and it adds the race detector, `govulncheck` and a short fuzz run. `selfhost/test.sh` proves the installer: install, update, backup, restore and going back from a broken release.

[Apache License 2.0](LICENSE).
