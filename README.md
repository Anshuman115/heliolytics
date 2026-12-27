<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/images/wordmark-white.svg">
    <img src=".github/images/wordmark-black.svg" alt="Heliolytics" width="340">
  </picture>
</p>

<h3 align="center">Self-hosted health analytics for the Amazfit Helio Strap</h3>

<p align="center">
  <a href="https://heliolytics.anshuman115.in">Website</a> ·
  <a href="https://dashboard-heliolytics.anshuman115.in/demo/">Live demo</a> ·
  <a href="https://heliolytics.anshuman115.in/self-hosting/">Setup guide</a> ·
  <a href="https://github.com/Anshuman115/heliolytics-app/releases/latest">Android app</a>
</p>

<a href="https://dashboard-heliolytics.anshuman115.in/demo/"><img src=".github/images/hero.webp" alt="The Heliolytics dashboard and Android app, with sample data"></a>

## What is Heliolytics?

The Helio Strap has no screen. Heliolytics reads it over Bluetooth, stores everything on a server you own, and shows you how you slept, how recovered you are and how hard you trained.

It has three parts: an Android app, a server and a browser dashboard. This repository is the server. You can click through the [demo](https://dashboard-heliolytics.anshuman115.in/demo/) without installing anything.

## What you get

- **Recovery score:** the strap's own readiness score for the night, with its parts for HRV (heart rate variability), resting heart rate, breathing and skin temperature. Heliolytics turns it into one word of advice: Push, Train, Easy or Rest. After a few nights it also compares your readings with your own normal.
- **Sleep:** stages, naps, a sleep score and what pulled it up or down.
- **Heart and body:** heart rate through the day, HRV, SpO2, stress, breathing and skin temperature.
- **Workouts:** the ones the strap records, plus the ones you record on the phone. The phone has 45 sports, with live heart rate and a GPS route for outdoor ones.
- **Trends:** most measurements by day, week, month or six months. Recovery, sleep, stress, HRV and resting heart rate also show a full year.
- **Backups:** one every day and one before every update.

![Today, a night's sleep, a year of recovery and a live run in the Android app](.github/images/app.webp)

## Install

You need a Linux machine with Docker and 2 GB of memory, an Android phone, and a Helio Strap that was paired once with the Zepp app.

```sh
curl -fsSL https://github.com/Anshuman115/heliolytics/releases/latest/download/setup.sh | bash
```

Setup asks for a password and how your phone will reach the server, then prints an address. Type both into the [Android app](https://github.com/Anshuman115/heliolytics-app/releases/latest) and pair your strap. The [setup guide](https://heliolytics.anshuman115.in/self-hosting/) walks through every step.

To update later, run `./heliolytics update`. If the new version does not start, it goes back to the old one.

## Your data

Your data is stored on your server. There is no Heliolytics account to create, and no AI service reads your data. The dashboard runs in your browser and talks straight to your server.

If you use Cloudflare Tunnel to reach the server, traffic passes through Cloudflare. Tailscale or your own domain avoids that.

Recovery is a fitness estimate and not medical advice.

## The other repositories

- [heliolytics-app](https://github.com/Anshuman115/heliolytics-app): the Android app
- [heliolytics-web](https://github.com/Anshuman115/heliolytics-web): the website and the dashboard

## Documentation

- [Self-hosting](docs/features/self-hosting.md): updates, backups and moving to another machine
- [How the recovery score works](docs/features/readiness-score.md)
- [Sign-in and security](docs/features/auth-and-security.md)
- [AI settings and chats](docs/features/ai.md), [briefs](docs/features/briefs.md) and the [journal](docs/features/journal.md)
- [Sign in with ChatGPT](docs/features/chatgpt-sign-in.md)
- [How strap data is read](docs/features/ingest-and-parsing.md) and [stored](docs/features/storage-and-schema.md)
- [API reference](docs/features/metrics-api.md)
- New to Go? [Learn it through this code](docs/features/go-basics.md), then [follow one request](docs/features/go-request-walkthrough.md)

## Development

The server is written in Go 1.26 and uses PostgreSQL 16 with TimescaleDB.

```sh
go run ./cmd/server
go test -count=1 ./...
go vet ./...
```

The server needs a database and the settings in [Sign-in and security](docs/features/auth-and-security.md). The database tests also need `TEST_DATABASE_URL`, `HELIOLYTICS_TEST_DB_CONTAINER_ID` and `HELIOLYTICS_TEST_DB_IMAGE`; without them they fail. `.github/ci/backend.sh` runs everything CI runs, and `selfhost/test.sh` tests the installer.

## License

[Apache 2.0](LICENSE). Heliolytics is an independent project and is not affiliated with Amazfit or Zepp.
