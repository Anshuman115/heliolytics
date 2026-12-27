# Self-hosting

Run your own Heliolytics server on any Linux machine, a home server or a VPS, with an amd64 or arm64 processor and 2 GB of memory. You need Docker with Compose, and nothing else: no Go, no Git, no copy of this repository.

## Install

```sh
curl -fsSL https://github.com/Anshuman115/heliolytics/releases/latest/download/setup.sh | bash
```

Setup makes a `heliolytics` folder where you run it, asks four questions, starts the server and prints the **Server URL**. Type that address and your password in the Heliolytics app. Setup generates every other secret itself.

You can run setup again at any time. It keeps your data, password and secrets, and lets you change how the server is reached.

## How your phone reaches the server

The app needs an https address. Setup offers four ways:

| Choice | Use it when | What setup does |
|---|---|---|
| Cloudflare Tunnel | You have a domain on Cloudflare | Runs the tunnel. You create it in the Cloudflare dashboard and paste its token. Its public hostname uses type HTTP and URL `api:8080` |
| Your own domain | The domain points to this machine, and ports 80 and 443 are open | Runs Caddy, which gets and renews the certificate |
| Tailscale | You have no domain, or want no public address | Publishes the server inside your Tailscale network. Tailscale must already run on this machine and on the phone |
| My own proxy | You already run a tunnel or a reverse proxy | Joins its Docker network, or listens on `127.0.0.1`. It prints the address to use |

With your own proxy, the proxy must set `X-Forwarded-For`. The server uses its last address to limit password guesses per visitor.

## Manage the server

Run these inside the `heliolytics` folder:

| Command | Does |
|---|---|
| `./heliolytics status` | Shows the address, version, containers and last backup, and tests the address |
| `./heliolytics update` | Saves a backup, then moves to the latest version. If the new version does not start, it goes back to the old version and data |
| `./heliolytics password` | Sets a new password and signs out every device |
| `./heliolytics devices`, `revoke ID` | Lists signed-in devices, or signs one out |
| `./heliolytics connect NAME` | Creates a read-only token for an AI client, such as Claude, and shows how to add the server there. The token is shown once. See [connect an AI client](auth-and-security.md#connect-an-ai-client) |
| `./heliolytics backup` | Saves a backup now |
| `./heliolytics restore FILE` | Replaces all data with a backup. A broken file changes nothing |
| `./heliolytics start`, `stop`, `logs` | Starts, stops, or shows the logs |
| `./heliolytics uninstall` | Removes the server. It erases the data only when you type `delete` |

## Your own dashboard

The server already accepts the dashboard at `https://dashboard-heliolytics.anshuman115.in`. If you host your own copy, add its address in `compose.override.yaml` inside the `heliolytics` folder. An update keeps that file, while setup rewrites `.env`.

```yaml
services:
  api:
    environment:
      DASHBOARD_ORIGINS: https://dashboard.example.com
```

Then apply it:

```sh
./heliolytics start
```

Use the address exactly as `https://host` or `https://host:port`, with no path or trailing slash. Separate more than one with commas. A wrong value stops the server from starting, and `./heliolytics logs api` names the variable.

If setup joined your proxy's Docker network, it wrote `compose.override.yaml` itself. Add the `environment` lines under its `api` service, and add them again if you run setup again.

## Files

| File | Holds |
|---|---|
| `.env` | Your settings and secrets, readable only by you |
| `compose.yaml` | The containers. An update replaces it |
| `compose.override.yaml` | Your own Compose changes. An update keeps it |
| `backups/` | One backup a day. Setup asks how many days to keep |
| `.previous/` | The files of the version before the last update |

The database lives in the Docker volume `heliolytics_pgdata`. Copy `backups/` to another machine now and then: a backup on a broken disk helps nobody.

**Move to another machine:** install there, copy a backup over, then run `./heliolytics restore FILE`. If the address changes, type the new one in the app under You › Server.

## What runs

| Service | Does | Reachable from |
|---|---|---|
| `db` | PostgreSQL 16 with TimescaleDB | Only the containers below, on a network without internet |
| `migrate` | Creates the API's database role and updates the schema, then stops | Nothing |
| `api` | The Heliolytics API | `127.0.0.1` and the proxy |
| `backup` | Writes the daily backup | Nothing |
| `tunnel` or `caddy` | Runs only for Cloudflare Tunnel or your own domain | The internet |

Images are pinned by version, and third-party images also by digest. The API runs as a normal user, on a read-only filesystem, with no Linux capabilities. Its database role cannot change the schema or the password.

## Releases

Push a tag such as `v1.2.0` on `main`. `.github/workflows/release.yml` then:

1. Runs `selfhost/test.sh` on amd64 and arm64. It installs, signs in, updates, backs up, restores, and checks that a broken release goes back by itself.
2. Pushes the image to `ghcr.io/anshuman115/heliolytics-api`.
3. Publishes a GitHub release with `setup.sh`, `compose.yaml` and `heliolytics`. `selfhost/package.sh` writes the version into them.

Run the same test locally with `bash selfhost/test.sh`. It needs Docker and uses only `heliolytics-selftest` resources.

A schema change is a new file in `internal/schema/migrations/`. A new TimescaleDB image also needs `ALTER EXTENSION timescaledb UPDATE` in that release's migration.
