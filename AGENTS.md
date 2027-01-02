# Instructions for coding agents

This project is Kilroy Fleet, or Kilroy for short. The server command is `kilroy`. In the docs and code, a "walkaround" is one trip around a vehicle and its trailers, not the product.

Read these before starting any issue:

1. `docs/SPEC.md`: what the product does. Issues cite its requirement IDs, such as INS-4.
2. `docs/CONTRACTS.md`: shared names, enums, verdict rules and status changes. It wins over an issue.

## Layout

| Path | Contents | License |
| --- | --- | --- |
| `api/` | `openapi.yaml`, with one file per area in `api/paths/` and `api/schemas/` | AGPL-3.0 |
| `server/` | Go module: `cmd/kilroy`, `cmd/tagctl`, `internal/<area>`, `migrations/`, `queries/` | AGPL-3.0 |
| `web/` | React, TypeScript, Vite | AGPL-3.0 |
| `mobile/` | Expo app, including its own generated API client | Apache-2.0; the generated client is AGPL-3.0 |
| `deploy/` | Container image, Compose files and backup script | AGPL-3.0 |

Never copy code from `server/` or `web/` into `mobile/`: the licenses differ.

## Commands

Issue 01 creates these. All work from the repo root.

| Command | Does |
| --- | --- |
| `make generate` | Rebuilds sqlc, Go and TypeScript API code |
| `make check` | Generated-code check, lint, types, alert rules and unit tests for everything. Needs Docker for the alert rules |
| `make fuzz` | Looks for crashes in the tag address parser for 30 seconds; also runs in CI |
| `make test-integration` | Server tests against a real Postgres in a container |
| `make test-browser` | Dashboard tests in Chromium against the built server and a real Postgres |
| `make test-self-hosting` | Runs the commands of `docs/SELF_HOSTING.md`: installs, backs up, destroys the server, restores and compares, then upgrades from the previous release. Needs Docker and ports 80 and 443 |
| `make image` | Builds the container image |
| `make scan-secrets` | Looks for passwords and keys in every commit |
| `make scan-dependencies`, `make scan-image` | Look for known flaws in the libraries and in the container image. CI runs them when one of them changed, and once a day on `main` |
| `make build` | Builds `server/bin/kilroy` with the dashboard inside |
| `make build-android`, `make build-ios` | Build the driver app without signing keys, and check its permissions. The second also starts the app in a simulator, and checks that iPhone backups leave out its database and photos. CI runs the first when the app changed, and the second when its native code or settings changed and once a day on `main`; the second needs a Mac |
| `make test-android` | Tries the app from `make build-android` on an Android emulator against a real server, and times the first sync |
| `make build-android-fake-scanner` | Builds the app from `make build-android` again, with a scanner that takes a tag's text from the keyboard. Only for the next command; the two builds above fail if they contain it |
| `make test-walkaround` | Inspects a tractor and its trailer without a connection, on an Android emulator, and checks that the server gets exactly that, once |
| `make dev` | Runs Postgres, server and dashboard locally |
| `make seed` | Adds a sample fleet to the running `make dev`, if its database is empty |

## Working rules

- One issue per pull request. Stay inside its scope; open a new issue for anything else.
- Change the API file first, then run `make generate`. Never edit generated files.
- Migrations only go forward. Never edit one that is on `main`.
- Every endpoint needs a test that another org gets 404 and a test that a role without access gets 403.
- Write an audit entry for every administrative or compliance action.
- Submitted inspections, certifications and signatures are never updated or deleted by application code, apart from the retention job.
- A new way to cheat or break in goes in `docs/THREAT_MODEL.md`, with its test or as an accepted gap. A new endpoint that takes an ID needs a request in `server/internal/server/attacks_integration_test.go`.
- Never log passwords, tokens, PINs, tag keys or signature images.
- Do not use the phrase "Kilroy was here" in the product, artwork or docs.
- The app and dashboard never state that a vehicle is safe or compliant.
- Do not cross the design limits at the end of `docs/CONTRACTS.md`.
- If the spec is unclear, choose the simpler option that keeps the record accurate, and say so in the pull request.
- Issues labeled `needs-human` are not for agents.

## Done means

- Every acceptance box in the issue is met and shown by a test, or by a screenshot for visual work.
- `make check` passes, along with `make test-integration` for server changes and `make test-browser` for dashboard changes.
- User-facing text is plain English and lives in the translation file.
