# Authentication and security

The API has no user login. Two fixed credentials sign requests. `phone` can read and write. `web` can only read. `/health` and `/version` are public and skip the guard. The split keeps a write credential out of the web server process. It is not role-based access control, and it does not prove which handset sent a request.

## Signed request

Two headers carry the credential:

```text
X-Heliolytics-Auth: <kid>.<ts>.<nonce>.<mac>
X-Heliolytics-Content-SHA256: <sha256 of the exact body bytes>
```

- `kid` is `phone` or `web`.
- `ts` is whole Unix seconds. The server accepts it when `now-300 <= ts <= now+60`. Both edges are inclusive.
- `nonce` is 32 lowercase hex characters (16 random bytes).
- The body hash is the SHA-256 of the final body bytes, as 64 lowercase hex characters. An empty body hashes to `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`.
- `mac` is HMAC-SHA256 over the canonical text, keyed by the 32-byte secret of that kid, as 64 lowercase hex characters.

Each header must appear exactly once. The auth header is at most 512 characters.

The guard also checks the body headers before the MAC:

- A `GET` has no `Content-Type` and no body.
- A `PUT` has `Content-Type: application/json`.
- A `POST` has `multipart/form-data` with only a `boundary` parameter.
- A `Content-Encoding` other than `identity` is refused.

A request that breaks one of these rules gets 400 `invalid_body`.

## Canonical text

The canonical text is eight fields, joined by one newline, in this order:

```text
<kid>
<ts>
<nonce>
<METHOD>
<escapedPath>
<rawQuery>
<declared body hash>
<Content-Type>
```

The server converts the method to uppercase. No newline follows the last field, so an empty Content-Type leaves an empty last field. The raw query is signed as sent: a new parameter order or an added parameter breaks the MAC. The Content-Type includes the multipart boundary. Hash the multipart body after you finalize it, and never serialize it again. `auth.CanonicalText` in `internal/auth/signing.go` builds this text. `internal/auth/testdata/signing.json` holds five test vectors.

## Replay defense

Consumed nonces live in the `auth_nonces` table. The key is `(kid, nonce)`, and `expires_at` is `ts + 301` seconds. That is the first second at which the timestamp can no longer authenticate. One atomic insert consumes the nonce. It reuses a stored row only after that row has expired. Exactly one concurrent request wins, and every other request gets 401.

The guard consumes the nonce last. A request that fails the signature, permission, rate limit, body or route preparation check records no nonce. The guard checks the time window again just before it consumes the nonce.

`cmd/server` deletes expired rows every ten minutes. The purge only limits the table size. Replay rejection does not depend on it. The rows are in the database, so a restart, a second instance or a second pool cannot make a used nonce valid again.

## Verification order

`Guard.Protect` in `internal/middleware/hmac.go` runs these checks in order on each signed route:

1. Header presence and shape, and the body header rules.
2. Client identity and the per-client rate limit.
3. Key lookup, time window and MAC.
4. Permission: a `web` request that is not `GET` gets 403 `forbidden`.
5. The per-kid rate limit.
6. For `PUT /api/profile` and `POST /api/ingest` only: a body read slot.
7. The bounded body read and the body hash check.
8. Route preparation, which parses the body of the two write routes.
9. A second time window check, then nonce consumption.
10. The handler.

The responses are JSON. The server log records the reason for each 401. These failures get 401 `unauthorized`:

- a missing or malformed header
- an unknown kid
- a timestamp outside the window
- a MAC mismatch
- a body hash mismatch
- a replayed nonce

A rate limit gets 429 `rate_limited` with `Retry-After`. A busy body slot gets 503 `server_busy` with `Retry-After: 1`. A body that is still unread at the request deadline gets 503 `request_timeout`. A body above the route limit gets 413 `payload_too_large`.

## Rate limits

The guard applies both limits only to signed routes. `/health` and `/version` have no rate limit.

- `RATE_LIMIT_PER_MIN` (default 120) applies per client identity. It runs after the header shape check and before the MAC, so requests with a bad MAC also use tokens.
- `RATE_LIMIT_PER_KEY_PER_MIN` (default 600) applies per kid. It runs after the MAC and the permission check.

Both limits are in-process token buckets. Each bucket holds up to one minute of tokens. The client table keeps at most 10000 keys and drops the least recently used key. The limits protect one process only.

Client identity is the socket peer address. The server never reads `X-Forwarded-For` or `X-Real-IP`. With `TRUST_PROXY=true`, the server reads `CF-Connecting-IP`, but only when the peer address is inside `TRUSTED_PROXY_CIDRS`. A trusted peer that sends a missing, repeated or invalid `CF-Connecting-IP` gets 400 `invalid_proxy_header`. Set `TRUST_PROXY=true` only behind the trusted proxy.

## Body limits

`POST /api/ingest` accepts at most 16 MiB, multipart envelope included. An upload of exactly `session`, `catalog` and one `0x07_raw.bin` part accepts at most 32 MiB; any other upload over 16 MiB gets 413. `PUT /api/profile` accepts at most 64 KiB. A `GET` route accepts no body.

`MAX_CONCURRENT_BODY_READS` (default 2) sets the number of body read slots. The two write routes share these slots. A request takes a slot before it reads the body and holds it until the handler returns. Only a `phone` request reaches the slot, because a `web` write already got 403.

## Credentials and configuration

Set both signing keys:

```dotenv
HELIOLYTICS_WEB_API_KEY=web.<64 lowercase hex>
HELIOLYTICS_PHONE_API_KEY=phone.<64 lowercase hex>
```

Each value needs its own prefix, and the two secrets must differ. A missing, empty or malformed key stops startup. The server also holds the SHA-256 digest of the published example secret and refuses a key that matches it.

`config.Load` in `internal/config/config.go` reads the environment once. An error names the variable and never prints its value. A malformed value is an error and never falls back to the default. `config.Load` does not exit the process. The caller does. `commit` and `builtAt` come from linker flags, not from the environment. `/version` reports `null` for each value that the build did not set.

| Variable | Default | Notes |
|---|---|---|
| `DATABASE_URL` | none | Required |
| `HELIOLYTICS_WEB_API_KEY` | none | Required, `web.<64 lowercase hex>`, GET only |
| `HELIOLYTICS_PHONE_API_KEY` | none | Required, `phone.<64 lowercase hex>`, read and write |
| `ADDR` | `:8080` | Listen address. An empty value is an error |
| `RATE_LIMIT_PER_MIN` | `120` | Positive integer. Per-client token bucket |
| `RATE_LIMIT_PER_KEY_PER_MIN` | `600` | Positive integer. Per-kid token bucket |
| `REQUEST_TIMEOUT_SECONDS` | `90` | Integer from 1 to 90. The handler deadline |
| `MAX_CONCURRENT_BODY_READS` | `2` | Positive integer. Body read slots |
| `TRUST_PROXY` | `false` | Exactly `true` or `false` |
| `TRUSTED_PROXY_CIDRS` | none | Comma-separated CIDRs. Required when `TRUST_PROXY=true` |

The API reads no web session secret. The web application owns that secret.

## Socket limits

`cmd/server` sets these `http.Server` limits:

- a 5 s read header timeout
- 95 s read and write timeouts
- a 60 s idle timeout
- a 16 KiB header limit

The request deadline (1 to 90 s) is shorter than the write timeout. On SIGINT or SIGTERM, the server stops accepting requests and waits up to 30 s for the requests in progress. It then stops the purge loop and closes the pool.

## Key files

| File | Role |
|---|---|
| `internal/auth/signing.go` | Canonical text, header parsing, MAC check, key set |
| `internal/store/auth_nonces.go` | Atomic nonce consumption and expiry purge |
| `internal/middleware/hmac.go` | Ordered guard checks |
| `internal/middleware/ratelimit.go` | Client identity, token buckets, body read slots |
| `internal/middleware/timeout.go` | Handler deadline and the 503 response |
| `internal/api/routes.go` | Route table, body limits and guard setup |
| `internal/config/config.go` | Environment configuration |
