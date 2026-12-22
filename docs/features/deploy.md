# Deployment and operations

The service runs on one host with Docker Compose. The backend checkout and the web checkout sit side by side:

```text
projects/
  heliolytics/       this repository
  heliolytics-web/   the web dashboard
```

Compose always builds the web image from `../heliolytics-web`. `HELIOLYTICS_WEB_DIR` changes only the checkout that the scripts check for a clean `main` and record as `HELIOLYTICS_WEB_COMMIT`.

## Quick start

```sh
cd projects/heliolytics
deploy/install.sh          # creates deploy/.env and generates every secret
deploy/deploy-all.sh       # builds and starts db, api and web
deploy/deploy-cloudflare.sh   # optional: starts the Cloudflare tunnel connector
```

1. Run `deploy/install.sh` in a terminal. It asks for the web dashboard password and, optionally, the Cloudflare tunnel token. It fills only empty values, so you can run it again.
2. Run `deploy/deploy-all.sh`.
3. Optional: run `deploy/deploy-cloudflare.sh`.
4. Configure the phone app with `HELIOLYTICS_PHONE_API_KEY` from `deploy/.env`.

## Scripts

| Script | Does | Leaves alone |
|---|---|---|
| `deploy/install.sh` | Creates `deploy/.env` and fills empty secrets | Existing values |
| `deploy/deploy.sh` | Rebuilds and restarts `api` | Database, web, tunnel, Adminer |
| `deploy/deploy-all.sh` | Rebuilds and starts `db`, `api` and `web` | Data, tunnel, Adminer |
| `deploy/reset-db.sh` | Deletes the database volume, then rebuilds and starts `db`, `api` and `web` | Tunnel, Adminer |
| `deploy/deploy-cloudflare.sh` | Starts or updates the tunnel connector | Everything else |
| `deploy/deploy-adminer.sh [start\|stop]` | Starts or stops Adminer on `127.0.0.1:8081` | Everything else |

`deploy.sh` and `deploy-all.sh` refuse a checkout that is not a clean `main`. `deploy.sh` checks the backend checkout, and `deploy-all.sh` checks both checkouts. They write the deployed commits and the build time into `deploy/.env`, run the validator, and only then build. `reset-db.sh` asks you to type `DELETE`.

## Services

| Service | Container | Image or build | Port |
|---|---|---|---|
| `db` | `heliolytics-db` | `timescale/timescaledb:2.30.2-pg16` | none |
| `api` | `heliolytics-api` | `Dockerfile` at the repository root | `127.0.0.1:8080` |
| `web` | `heliolytics-web` | `../heliolytics-web/Dockerfile` | `127.0.0.1:3000` |
| `adminer` | `heliolytics-adminer` | `adminer:6.1.2-standalone`, `tools` profile | `127.0.0.1:8081` |
| `cloudflared` | `cloudflared` | `cloudflare/cloudflared:2026.10.5`, separate project | none |

`db`, `api`, `web` and `adminer` belong to the Compose project that `COMPOSE_PROJECT_NAME` names in `deploy/.env`. The example value is `heliolytics`. The database volume is `<project>_pgdata`. `API_PORT`, `WEB_PORT` and `ADMINER_PORT` change the loopback ports.

Adminer is off by default. To use it:

1. Run `deploy/deploy-adminer.sh`.
2. Open an SSH tunnel: `ssh -L 8081:127.0.0.1:8081 <host>`.
3. Log in to server `db` as `heliolytics` with `POSTGRES_PASSWORD`.
4. Run `deploy/deploy-adminer.sh stop` when you are done.

The networks are:

- `data` is internal. It carries the traffic from the API to the database. `DATA_SUBNET` must match the host lines in `deploy/pg_hba.conf`.
- `application` is internal. It carries the traffic from the web app to the API.
- `ingress` is a bridge network with outside access, named `<project>_ingress`. The tunnel connector joins it at `CLOUDFLARED_IP`.
- `tools` is a bridge network for the Adminer loopback port.

## Cloudflare tunnel

`deploy/cloudflared/docker-compose.yml` runs the connector as a separate Compose project named `cloudflared`. One tunnel can therefore serve other applications on the same host, and no Heliolytics script stops or recreates it.

1. In Cloudflare Zero Trust, create a tunnel. Copy its token into `CLOUDFLARE_TUNNEL_TOKEN`.
2. Add public hostnames with the origins `http://api:8080` and `http://web:3000`.
3. Run `deploy/deploy-cloudflare.sh` after `deploy/deploy-all.sh` has created the ingress network.

To route services that run directly on the host:

1. Copy `deploy/cloudflared/docker-compose.override.example.yml` to `deploy/cloudflared/docker-compose.override.yml`.
2. Use `http://host.docker.internal:<port>` as the origin of each service.
3. In the host firewall, allow `INGRESS_SUBNET` to reach those ports.

Do not commit the override file.

## Configuration

`deploy/.env` is the only secret file. Keep it at mode 0600. `deploy/.env.example` shows the command that generates each value. The deploy scripts run `deploy/validate-env.sh`, which checks the env file and the resolved Compose configuration:

| Variable | Rule |
|---|---|
| `COMPOSE_PROJECT_NAME` | Compose project for `db`, `api`, `web` and `adminer`. Must not be empty |
| `HELIOLYTICS_COMMIT`, `HELIOLYTICS_WEB_COMMIT` | Full lowercase 40-character SHA, written by the deploy scripts |
| `HELIOLYTICS_BUILT_AT` | RFC3339 UTC, written by the deploy scripts |
| `POSTGRES_PASSWORD`, `APP_DB_PASSWORD` | 64 lowercase hex each, distinct |
| `HELIOLYTICS_WEB_API_KEY` | `web.<64 lowercase hex>` |
| `HELIOLYTICS_PHONE_API_KEY` | `phone.<64 lowercase hex>`, with a secret different from the web secret |
| `HELIOLYTICS_SESSION_SECRET` | 64 lowercase hex, different from both API secrets |
| `HELIOLYTICS_WEB_PASSWORD_HASH` | One single-quoted `scrypt$N=32768$r=8$p=3$<salt>$<hash>` line |
| `TRUST_PROXY`, `TRUSTED_PROXY_CIDRS` | `true`, and single-host CIDRs such as `<CLOUDFLARED_IP>/32` |
| `COOKIE_SECURE` | `true` |

The validator also refuses an API that receives the web session secret or the password hash. It refuses a web service that receives the phone key or a database URL.

To change the web password:

1. Empty `HELIOLYTICS_WEB_PASSWORD_HASH` in `deploy/.env`.
2. Run `deploy/install.sh`.
3. Run `deploy/deploy-all.sh`.

## Health checks

`GET /health` returns `200 ok` and does not read the database. `GET /version` returns the commit and build time compiled into the binary.

The Compose health checks are:

- `db` logs in over loopback as the owner role and runs `SELECT 1`.
- `api` runs `/usr/local/bin/api -healthcheck`. It accepts only a 200 with the body `ok` from the loopback `/health`, within two seconds.
- `web` fetches its own `/login` route.

None of them proves that the schema, the grants or ingest work. The empty database initialization checks the schema.

## Database initialization

The database image runs the mounted init files on an empty volume, in this order:

1. `deploy/initdb/00_roles.sh` creates `heliolytics_app` with `LOGIN`, `NOSUPERUSER`, `NOCREATEDB`, `NOCREATEROLE` and `NOREPLICATION`. `APP_DB_PASSWORD` reaches SQL as one quoted literal. The role also gets a 30 s `statement_timeout` and a 60 s `idle_in_transaction_session_timeout`.
2. `schema.sql` creates the extensions, tables, indexes, constraints, view, function and grants.

The role exists before `schema.sql` grants anything to it.

Before the first request, every application table is empty. To check this, run:

```sh
docker exec heliolytics-db sh -c \
  'PGPASSWORD="$POSTGRES_PASSWORD" psql -h 127.0.0.1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc \
  "SELECT relname, n_live_tup FROM pg_stat_user_tables ORDER BY relname"'
```

Health data enters only through signed `phone` uploads. A signed `web` read can create a nonce row and nothing else.

The database server uses the mounted `postgresql.conf` and `pg_hba.conf`. Each bind mount sets `create_host_path: false`, so a missing file stops the start.

`deploy/postgresql.conf` sets 512MB `shared_buffers`, 1536MB `effective_cache_size`, 4MB `work_mem`, 128MB `maintenance_work_mem`, 40 connections and four TimescaleDB background workers. TimescaleDB telemetry is off.

## Network and transport threat model

The database has no host port. Only containers on the internal `data` network can reach it. `pg_hba.conf` accepts SCRAM logins for the owner and app roles from loopback and `172.30.0.0/24`, and rejects everything else.

`postgresql.conf` sets `ssl = off`, so traffic from the API to the database crosses a Docker bridge as plain text. SCRAM authenticates the login but does not encrypt the traffic. This setup is safe only on a single host where the database network is not published and the Docker and host root users are trusted.

## Proxy trust

Compose sets `TRUST_PROXY=true`, and `TRUSTED_PROXY_CIDRS` names only the connector address. The API reads one `CF-Connecting-IP` header only from that socket peer. A missing, repeated or malformed header from the trusted peer gets 400. For other peers, the API uses the socket address and ignores forwarded headers.

This is safe only while the connector is the only path from the internet to the API loopback port.

## Images and updates

The images are pinned by tag and digest:

| Role | Reference |
|---|---|
| Go builder | `golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe` |
| API runtime | `gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab` |
| Database | `timescale/timescaledb:2.30.2-pg16@sha256:6f139d56042989bd35f50ba5986e492cd32e35cc6778c50be2659add298dc09f` |
| Adminer | `adminer:6.1.2-standalone@sha256:49a7d30e71de97fb18933ffe7d46cc2b343c49fd7a63a7791c8be2548eb65115` |
| Cloudflared | `cloudflare/cloudflared:2026.10.5@sha256:1b1d34d0a9c0bfca9de72db8460d328db3f19edd2b96169114e3e893a97bbe53` |
| Web Node | `node:24.22.0-alpine3.24@sha256:44fce696f38ba8c987c4db89954051000bbd05ffd8d8659ba15ed4a8602e937f` |

To update an image:

1. Pick an exact published tag.
2. Get the digest of the multi-arch index with `docker buildx imagetools inspect`.
3. Check that the index has a `linux/arm64` child.
4. Update the Compose file or the Dockerfile.
5. Rebuild.

The API image compiles only `./cmd/server` and contains only `/usr/local/bin/api`. The build args `GIT_SHA` and `BUILD_TIME` set the commit and build time that `/version` reports.

## Backups

`deploy/backup-db.sh` dumps the database of the project that `COMPOSE_PROJECT_NAME` names. It copies the dump to `BACKUP_DESTINATION` over SSH and compares the SHA-256 of the remote copy. It deletes local and remote dumps older than `BACKUP_KEEP_DAYS` (default 30). The timer in `deploy/systemd/` runs it every day at 03:00 UTC, plus a random delay of up to 15 minutes.

1. In `deploy/systemd/heliolytics-backup.service`, set `User`, `Group` and `WorkingDirectory` to your deploy account.
2. Install the script, the env file and the units:

```sh
sudo install -Dm700 deploy/backup-db.sh /usr/local/libexec/heliolytics-backup
sudo install -Dm600 deploy/backup.env.example /etc/heliolytics/backup.env
sudo install -m644 deploy/systemd/heliolytics-backup.service deploy/systemd/heliolytics-backup.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now heliolytics-backup.timer
```

3. In `/etc/heliolytics/backup.env`, set `HELIOLYTICS_DEPLOY_DIR`, `BACKUP_DIR` and `BACKUP_DESTINATION`.

## Tests

`deploy/tests/deploy-ops-test.sh` needs Linux and Docker. It tests the installer, the validator, the script refusals, a fresh initialization, the role grants, a backup and a restore. It uses only `heliolytics-d01-*` and `heliolytics-restore-*` resources.
