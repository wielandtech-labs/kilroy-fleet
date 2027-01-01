# Contributing

You need Go, Node, Docker, Git and `make`. The Makefile fetches every other tool at a pinned version.

| Command | Does |
| --- | --- |
| `make check` | Generated-code check, license headers, lint, types and unit tests |
| `make test-integration` | Server tests against a real Postgres in a container |
| `make test-browser` | Dashboard tests in Chromium, against the built server and a Postgres container. Run `npm ci` and `npx playwright install chromium` in `web/` once |
| `make test-self-hosting` | Runs the commands of the [self-hosting guide](docs/SELF_HOSTING.md) in containers. Needs Python, and ports 80 and 443. It refuses to start if this computer already has a Compose project named `kilroy` |
| `make scan-secrets`, `make scan-dependencies`, `make scan-image` | Look for secrets in every commit, and for known flaws in the libraries and in the container image. To ignore one, give the reason in `osv-scanner.toml` |
| `make build` | Builds `server/bin/kilroy` with the dashboard inside |
| `make build-android`, `make build-ios` | Build the driver app for testing, without signing keys. The first needs the Android SDK and Java 17, the second a Mac with Xcode and CocoaPods |
| `make generate` | Rebuilds generated code |
| `make test-android`, then `make build-android-fake-scanner` and `make test-walkaround` | Try the driver app on a running Android emulator, against a real server. If one fails, look in `test-results/` for screenshots and logs |
| `make dev` | Runs Postgres, the server and the dashboard |
| `make seed` | Adds a sample fleet to the running `make dev`, and prints who can sign in. Needs Python |

[AGENTS.md](AGENTS.md) has the working rules. They apply to people as well as coding agents.

## Server code

- Add a migration as `server/migrations/NNNNN_name.sql`, starting with `-- +goose Up`. Migrations only go forward, so leave out `Down`.
- In an integration test, `testdb.New(t)` returns a migrated database that only that test uses.
- Tests of the S3 storage run against a gateway in a container, which answers like S3.
- Take the time from a `clock.Clock`. The linter rejects `time.Now` outside `server/internal/clock`.

- The guide in `docs/SELF_HOSTING.md` is a test. Each block of commands says above it whether CI runs it.

## Release

Push a tag such as `v1.2.3` on a commit of `main`. GitHub then tests the upgrade from the previous release, publishes the signed image, and adds a release page. After the very first release, make the package public in its settings on GitHub.

## Dashboard code

- Add a screen to `web/src/screens.tsx`, with the roles that can open it. The main menu follows from that list.
- Put every text that people read in `web/src/text/en.json`.
- Call the generated client through `call()`, which turns every failure into an `ApiError`.
- Use the parts in `web/src/components/`. With `npm run dev` in `web/`, `/gallery.html` shows them all.

## Driver app code

- Run `npm ci`, then `npx expo run:android` or `npx expo run:ios` in `mobile/`, for a development build on an emulator or phone. Only development builds accept a server address with `http`.
- Expo creates `mobile/android` and `mobile/ios` from `app.json`. Change `app.json`, not those folders.
- Add a screen to `mobile/src/app/`, then to `_layout.tsx` with the state in which it can open.
- Put every text that people read in `mobile/src/text/en.json`.
- Call the server as the signed-in driver through `session.authorized()`, which renews expired tokens one request at a time.
- Save every picture from the camera with `savePhoto()` in `mobile/src/photos/`, which makes it smaller and removes the location.
- Code for the phone itself, in Kotlin and Swift, is in `mobile/modules/`.

## Submit a change

Open a pull request against `main`, with one issue per pull request. By opening it, you agree that your change is licensed under the license that covers each file, as listed below.

## Licenses

| Path | License | Header |
| --- | --- | --- |
| `mobile/`, except `mobile/api/client.gen.ts` | [Apache-2.0](mobile/LICENSE) | `SPDX-License-Identifier: Apache-2.0` |
| Everything else | [AGPL-3.0 or later](LICENSE) | `SPDX-License-Identifier: AGPL-3.0-or-later` |

Put the header in a comment within the first five lines of every source file. Never copy code from `server/` or `web/` into `mobile/`.
