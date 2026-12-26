# Authentication and security

One server holds one person's data behind one password. The app or the dashboard sends the password once and gets a token. Every later request carries the token. `/health`, `/version` and `POST /api/auth/login` need no token.

## Sign in

```text
POST /api/auth/login
{"password": "...", "deviceName": "Pixel 9", "client": "app"}

200 {"token": "hlt_...", "serverId": "..."}
```

`client` is `app` or `dashboard`. An app can read and write. A dashboard can only read, so a stolen dashboard token cannot change data.

| Status | Code | Meaning |
|---|---|---|
| 400 | `invalid_body` | A field is missing, unknown or out of range |
| 401 | `wrong_password` | The password is wrong |
| 429 | `rate_limited` | More than ten tries in 15 minutes from one address. See `Retry-After` |
| 503 | `not_set_up` | No password is set yet |
| 503 | `server_busy` | Two other sign-ins are being checked. Try again |

`serverId` is a random ID that the server keeps for life, across updates, restores and address changes. The app ties unsent data to it, so data never goes to another person's server.

`POST /api/auth/logout` deletes the token that sent it and returns 204.

## Use the token

```text
Authorization: Bearer hlt_...
```

A missing, malformed or unknown token gets 401 `unauthorized`. A dashboard write gets 403 `forbidden`, and so does an AI client anywhere but on `/mcp`. A token has no expiry. It ends on sign-out, on `./heliolytics revoke ID`, or when the password changes.

## Connect an AI client

`./heliolytics connect NAME` creates a device of kind `mcp` and prints its token once, with the steps for Claude and for Claude Code. The token opens only `POST /mcp`, which reads and never writes. The app and dashboard tokens do not open `/mcp`, and nobody can sign in as `mcp` with the password.

`./heliolytics devices` lists it and `./heliolytics revoke ID` ends it. A new password ends it too, so run `connect` again after that. The health data that a client reads goes to the company behind that client.

`/mcp` accepts any `Host` and `Origin`, because a tunnel sends its public name to a local address. The token is what protects it: a page in a browser does not have one, and the server gives such a page no access headers.

## Browser access

A dashboard that runs in a browser calls the API from another website, so the browser asks the server first which websites may read its answers. The server allows `https://dashboard-heliolytics.anshuman115.in` and the origins in `DASHBOARD_ORIGINS`. It matches the whole origin exactly and never allows `*` or cookies.

An allowed origin may send `GET` and `POST` with the `Authorization` and `Content-Type` headers, and can read `Retry-After`. Other origins get no access headers. The phone app sends no origin and is not affected. This controls browsers only: every route still needs its token.

## What the server stores

- The password as an Argon2id hash (19 MiB, two passes), in `server_settings`. It needs at least 12 characters.
- Each token as a SHA-256 hash, in `devices`. A token has 256 random bits, so a fast hash is enough.

A database copy therefore reveals neither. The API's database role can read the password hash but cannot change it: only the owner role behind `./heliolytics password` can.

## Guard order

`Guard.Protect` in `internal/middleware/guard.go` runs these checks on each route that needs a token:

1. The address limit, `RATE_LIMIT_PER_MIN`.
2. The token.
3. The permission.
4. The device limit, `RATE_LIMIT_PER_DEVICE_PER_MIN`.
5. For routes with a body: a body slot, then the content type and size. `/mcp` also takes `application/json; charset=utf-8`.
6. Route preparation, which parses the body. `/mcp` then gives its slot back, so a slow answer cannot block an upload.

A 429 has `Retry-After`. A busy body slot gets 503 `server_busy`. A body that is still unread at the request deadline gets 503 `request_timeout`. A body above the route limit gets 413 `payload_too_large`. The access log names the reason for each refusal and the device ID, never a token or a password.

`POST /api/ingest` accepts 16 MiB, or 32 MiB for an upload of exactly `session`, `catalog` and one `0x07_raw.bin` part. `POST /mcp` accepts 256 KiB. Other bodies are at most 64 KiB.

## Client address

The address is the socket peer. With `TRUST_PROXY=true` and a peer inside `TRUSTED_PROXY_CIDRS`, it is the last address in `X-Forwarded-For`, the one that the trusted proxy wrote itself. Earlier entries come from the visitor and are ignored. The limits are in-process and hold at most 10000 addresses.

## Transport

The API speaks plain HTTP. A tunnel or proxy in front of it provides https, and the app refuses any other address. Traffic to the database is not encrypted: it stays on a private Docker network on one machine. Responses carry `Cache-Control: no-store`, `Strict-Transport-Security` and `X-Content-Type-Options: nosniff`.

## Configuration

`compose.yaml` sets what a normal install needs. `config.Load` in `internal/config/config.go` reads the environment once. A malformed value stops the start, and the error names the variable without its value.

| Variable | Default | Notes |
|---|---|---|
| `DATABASE_URL` | none | Required |
| `ADDR` | `:8080` | Listen address |
| `RATE_LIMIT_PER_MIN` | `120` | Requests per address |
| `RATE_LIMIT_PER_DEVICE_PER_MIN` | `600` | Requests per signed-in device |
| `REQUEST_TIMEOUT_SECONDS` | `90` | 1 to 90 |
| `MAX_CONCURRENT_BODY_READS` | `2` | Bodies held in memory at once |
| `TRUST_PROXY` | `false` | `true` only behind a proxy that you control |
| `TRUSTED_PROXY_CIDRS` | none | Required with `TRUST_PROXY=true` |
| `DASHBOARD_ORIGINS` | none | More dashboard origins, comma separated. Added to the built-in one. Each is `https://host` or `https://host:port`, in lowercase with no path or trailing slash. `http` works only for `localhost`, `127.0.0.1` and `[::1]` |

The same program has five admin commands: `migrate`, `set-password` (reads the password from standard input), `devices`, `revoke ID` and `connect NAME [ADDRESS]`. They need a `DATABASE_URL` with the owner role. `migrate` also needs `APP_DB_PASSWORD`.

## Key files

| File | Role |
|---|---|
| `internal/auth` | Password hash, tokens, client kinds |
| `internal/api/login.go` | Sign-in and sign-out |
| `internal/middleware/guard.go` | Ordered checks |
| `internal/middleware/cors.go` | Browser access |
| `internal/middleware/ratelimit.go` | Client address, limits, body slots |
| `internal/store/auth.go` | Password, server ID and devices |
| `cmd/server/admin.go` | Admin commands |
