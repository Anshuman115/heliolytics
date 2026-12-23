<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/images/wordmark-white.svg">
    <img src=".github/images/wordmark-black.svg" alt="Heliolytics" width="320">
  </picture>
</p>

<p align="center">Self-hosted health analytics for the Amazfit Helio Strap. This repository is the server.</p>

<p align="center">
  <a href="https://github.com/Anshuman115/heliolytics/releases/latest"><img src="https://img.shields.io/github/v/release/Anshuman115/heliolytics?label=server" alt="Latest server release"></a>
  <a href="https://github.com/Anshuman115/heliolytics/actions/workflows/ci.yml"><img src="https://github.com/Anshuman115/heliolytics/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI status"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/Anshuman115/heliolytics" alt="Apache 2.0 license"></a>
</p>

<p align="center">
  <a href="https://heliolytics.anshuman115.in">Website</a> ·
  <a href="https://heliolytics.anshuman115.in/self-hosting/">Setup guide</a> ·
  <a href="https://dashboard-heliolytics.anshuman115.in/demo/">Live demo</a> ·
  <a href="https://github.com/Anshuman115/heliolytics-app/releases/latest/download/heliolytics.apk">Android app</a>
</p>

![The Heliolytics dashboard with sample data](.github/images/dashboard.png)

The phone app reads your strap and uploads the raw data to a server you run. The server parses it, stores it in PostgreSQL and works out your daily recovery, sleep and training numbers. You see them in the app and in the browser dashboard.

## Where everything is

| What | Address |
|---|---|
| Website | https://heliolytics.anshuman115.in |
| Setup guide | https://heliolytics.anshuman115.in/self-hosting/ |
| Dashboard | https://dashboard-heliolytics.anshuman115.in |
| Dashboard demo, sample data | https://dashboard-heliolytics.anshuman115.in/demo/ |
| Android app | [Download heliolytics.apk](https://github.com/Anshuman115/heliolytics-app/releases/latest/download/heliolytics.apk) |
| Server installer | [setup.sh](https://github.com/Anshuman115/heliolytics/releases/latest/download/setup.sh) |
| Your server | The https address that setup prints |

There is no shared Heliolytics server. The app and the dashboard both connect to yours.

## Install your own server

You need a Linux machine with Docker and 2 GB of memory.

1. Run setup. It asks for a password and how your phone reaches the server, then prints your server address.

   ```sh
   curl -fsSL https://github.com/Anshuman115/heliolytics/releases/latest/download/setup.sh | bash
   ```

2. Install the [Android app](https://github.com/Anshuman115/heliolytics-app/releases/latest/download/heliolytics.apk). Enter the server address and your password, then pair the strap.
3. After the first sync, open the [dashboard](https://dashboard-heliolytics.anshuman115.in) and connect it with the same address and password.

To update later, run `./heliolytics update` in the `heliolytics` folder. [Self-hosting](docs/features/self-hosting.md) explains the https choices, updates, backups and moving to another machine.

## API endpoints

All paths are on your own server, for example `https://heliolytics.example.com/api/sleep`. [Metrics API](docs/features/metrics-api.md) documents every parameter and response.

- **Public:** no sign-in.
- **Any token:** send `Authorization: Bearer <token>`. Signing in returns the token.
- **App only:** needs the token of a signed-in phone. A dashboard token can only read.

### Server and sign-in

| Endpoint | Access | Does |
|---|---|---|
| `GET /health` | Public | Answers `ok` when the server runs |
| `GET /version` | Public | Server version and build |
| `POST /api/auth/login` | Public | Signs in with the password |
| `POST /api/auth/logout` | Any token | Signs this device out |
| `POST /api/ingest` | App only | Uploads raw strap data |

### Daily numbers

| Endpoint | Access | Does |
|---|---|---|
| `GET /api/daily-metrics` | Any token | Daily summaries with readiness |
| `GET /api/week-summary` | Any token | Seven days and the week before |
| `GET /api/recovery-time` | Any token | Recovery time after the newest workout |
| `GET /api/steps` | Any token | Hourly steps and thirty daily totals |
| `GET /api/distance` | Any token | Distance for a day and thirty daily totals |
| `GET /api/floors` | Any token | Hourly floors climbed and thirty daily totals |
| `GET /api/on-your-feet` | Any token | Time walking, standing, running and sitting |
| `GET /api/your-normal` | Any token | Overnight signals against your usual range |
| `GET /api/check-ins` | Any token | A day's check-in answer |
| `PUT /api/check-ins/{date}` | App only | Saves a check-in |
| `GET /api/notes` | Any token | A day's note lines |

### Sleep

| Endpoint | Access | Does |
|---|---|---|
| `GET /api/sleep` | Any token | Nights and naps |
| `GET /api/sleep/{id}` | Any token | One sleep session |
| `PATCH /api/sleep/{id}` | App only | Corrects its times |
| `DELETE /api/sleep/{id}` | App only | Deletes it |
| `POST /api/sleep/{id}/restore` | App only | Restores it |
| `GET /api/sleep/deleted` | Any token | Deleted sessions |
| `GET /api/sleep/{date}/score` | Any token | Sleep score and its factors |
| `GET /api/nights/{date}/vitals` | Any token | Heart rate, HRV and breathing for a night |
| `GET /api/breathing` | Any token | Breathing disturbances |
| `GET /api/regularity` | Any token | Sleep regularity |
| `GET /api/sleep-plan` | Any token | The sleep plan |
| `PUT /api/sleep-plan` | App only | Saves the sleep plan |
| `GET /api/morning-summary` | Any token | A night against its plan |

### Workouts

| Endpoint | Access | Does |
|---|---|---|
| `GET /api/activities` | Any token | All workouts |
| `POST /api/activities` | App only | Adds a manual workout |
| `GET /api/activities/{id}` | Any token | One workout with zones and splits |
| `PATCH /api/activities/{id}` | App only | Edits it |
| `DELETE /api/activities/{id}` | App only | Deletes it |
| `POST /api/activities/{id}/restore` | App only | Restores it |
| `POST /api/activities/{id}/keep` | App only | Keeps an automatically detected workout |
| `GET /api/workout-suggestions` | Any token | Detected workouts to review |
| `POST /api/workout-suggestions/{id}/dismiss` | App only | Dismisses a suggestion |
| `PUT /api/workouts/{clientId}` | App only | Saves a workout recorded on the phone |
| `GET /api/workout-plans` | Any token | Saved interval plans |
| `POST /api/workout-plans` | App only | Saves an interval plan |

### Measurements

| Endpoint | Access | Does |
|---|---|---|
| `GET /api/metrics/hr` | Any token | Heart rate through the day |
| `GET /api/metrics/temperature` | Any token | Skin temperature |
| `GET /api/metrics/series` | Any token | HRV, stress, breathing or SpO2 |
| `GET /api/metrics/{metricId}/trend` | Any token | Weekly averages over 12 months |
| `GET /api/metrics/coverage` | Any token | Which data the server holds, and up to when |
| `GET /api/compare` | Any token | Two metrics side by side |
| `GET /api/wear-segments` | Any token | When the strap was worn |
| `GET /api/battery-history` | Any token | Strap battery and charges |

### Profile and goals

| Endpoint | Access | Does |
|---|---|---|
| `GET /api/profile` | Any token | Profile and preferences |
| `PUT /api/profile` | App only | Saves the profile |
| `GET /api/hr-zones` | Any token | Heart rate zones |
| `PUT /api/hr-zones` | App only | Saves the zones |
| `GET /api/goals` | Any token | Goals with limits and suggestions |
| `PUT /api/goals` | App only | Saves the goals |

## The three repositories

| Repository | What it does |
|---|---|
| [heliolytics](https://github.com/Anshuman115/heliolytics) | The server: parses strap data, stores it and serves the API |
| [heliolytics-app](https://github.com/Anshuman115/heliolytics-app) | The Android app: pairs with the strap, syncs and shows results |
| [heliolytics-web](https://github.com/Anshuman115/heliolytics-web) | The website and the browser dashboard |

## How it treats your data

- One person, one password. There are no user accounts and no third-party AI service.
- It keeps every accepted raw upload, so a better parser can be checked against the original bytes.
- A missing measurement stays empty and is never shown as zero.
- A day without enough data gets a status and no readiness score.
- There is no import of old history. A new server gets its data only from the app.

It reads activity minutes, workouts, PAI, stress, SpO2, skin temperature, breathing rate, heart rate, sleep with naps, and HRV.

## Documentation

| Document | Read it for |
|---|---|
| [Self-hosting](docs/features/self-hosting.md) | Install, https, updates, backups and releases |
| [Metrics API](docs/features/metrics-api.md) | Routes, parameters and responses |
| [Authentication](docs/features/auth-and-security.md) | Sign-in, tokens, rate limits and settings |
| [Readiness score](docs/features/readiness-score.md) | Inputs, weights and thresholds |
| [Ingest and parsing](docs/features/ingest-and-parsing.md) | Upload handling and the parsers |
| [Storage and schema](docs/features/storage-and-schema.md) | Tables, keys and grants |
| [Follow a Go request](docs/features/go-request-walkthrough.md) | The path from handler to query to JSON |
| [Learn Go through this backend](docs/features/go-basics.md) | Language basics with examples from this code |

## Develop

Go 1.26.12, PostgreSQL 16 with TimescaleDB 2.30, pgx and sqlc. HTTP uses the standard library. The server needs a database and the settings in [Authentication](docs/features/auth-and-security.md).

```sh
go run ./cmd/server
go test -count=1 ./...
go vet ./...
```

The database tests need `TEST_DATABASE_URL`, `HELIOLYTICS_TEST_DB_CONTAINER_ID` and `HELIOLYTICS_TEST_DB_IMAGE`. Each test creates its own database. A test fails, and never skips, when a setting is missing.

`.github/ci/backend.sh` runs the full CI gate and needs Docker. `selfhost/test.sh` tests install, update, backup, restore and going back from a broken release.

## License

[Apache License 2.0](LICENSE). Heliolytics is an independent open-source project, not affiliated with or endorsed by Amazfit or Zepp. Product names belong to their owners.
