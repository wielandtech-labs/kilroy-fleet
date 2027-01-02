# Kilroy Fleet

Self-hosted, open source vehicle inspections with proof that the driver visited each zone.

The project is at an early stage: this repository holds the plan, the base of the server, a dashboard that people can sign in to but that has no feature screens yet, and a driver app that can connect to a server and sign in, but has no inspections yet.

| File | Purpose |
| --- | --- |
| [docs/SPEC.md](docs/SPEC.md) | What the product does, and why |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Milestones, issues and what each one needs first |
| [docs/CONTRACTS.md](docs/CONTRACTS.md) | Shared names, verdict rules and status changes |
| [docs/SELF_HOSTING.md](docs/SELF_HOSTING.md) | How to install, upgrade, back up and restore your own server |
| [docs/THREAT_MODEL.md](docs/THREAT_MODEL.md) | How someone could cheat or break in, what stops them and what does not |
| [AGENTS.md](AGENTS.md) | Instructions for coding agents |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to build, test and submit a change |
| [SECURITY.md](SECURITY.md) | How to report a security problem |
| [issues/](issues/) | One file per GitHub issue |

## Issues

The [GitHub issues](../../issues) were created from the files in `issues/` by `scripts/create_issues.py`. GitHub is now the source of truth; the files record the original plan.

Start with "Repository scaffold, licenses and CI". The field test of NFC tags on a real truck can run at the same time and needs a person.

## Run the server

To run Kilroy for a fleet, follow the [self-hosting guide](docs/SELF_HOSTING.md). It uses containers, and gets HTTPS certificates by itself. This section describes the server program.

`make build` builds the dashboard and puts it inside one file, `server/bin/kilroy`, which needs only Postgres to run.

| Command | Does |
| --- | --- |
| `kilroy migrate` | Updates the database |
| `kilroy admin create --org "Example Freight" --name "Dana Reyes" --email dana@example.com` | Adds the first organization and its first admin, once, with draft inspection templates for tractors, trailers, straight trucks, buses and concrete mixers. Prints a link for choosing the admin's password |
| `kilroy admin reset-link --email dana@example.com` | Prints a new link for choosing a user's password, if the first was lost or has expired |
| `kilroy verdicts recompute` | Judges all scans again from the stored data, and prints each verdict that would change. Add `--save` to save the new verdicts too; the old ones stay on record. The server can keep running |
| `kilroy serve` | Runs the server |
| `kilroy backup --file backup.tar` | Copies the database and all photos to one new file. The server can keep running. `-` as the file means standard output. The master keys for tags are left out, unless you add `--include-tag-keys`. Ends with status 3 if the backup is good but photos were already lost |
| `kilroy backup confirm` | Notes that a backup from standard output was saved. Without that, the metrics do not count it, and [an alert](docs/SELF_HOSTING.md#get-alerts) says that there is no recent backup. `deploy/backup.sh` does this by itself |
| `kilroy restore --file backup.tar` | Fills an empty database and the photo storage from a backup, or leaves the database as it was if anything is wrong. Run `kilroy migrate` afterwards. Everyone then has to sign in again, and no old records are removed until an admin confirms the retention setting and the legal holds |

`backup` and `restore` run `pg_dump` and `psql`, which must be of the version of the database or newer. The container image has them for Postgres 18.

All commands read their settings from environment variables:

| Variable | Default | Meaning |
| --- | --- | --- |
| `KILROY_DATABASE_URL` | none, required | Postgres address, such as `postgres://user:password@host:5432/kilroy` |
| `KILROY_PUBLIC_URL` | none, required | Address that people open, such as `https://kilroy.example.com`. It must use HTTPS, except on `localhost` |
| `KILROY_LISTEN_ADDR` | `127.0.0.1:8080` | Address and port to listen on; `:8080` means every address |
| `KILROY_METRICS_ADDR` | none | Address and port for [Prometheus metrics](docs/SELF_HOSTING.md#the-metrics), such as `127.0.0.1:9464`. Do not open it to the internet |
| `KILROY_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `KILROY_TRUSTED_PROXIES` | none | Networks of the reverse proxies in front of the server, such as `127.0.0.1/32,172.16.0.0/12` |
| `KILROY_TAG_KEYS` | none | Master keys for secure tags, written `version:key` and separated by commas or line breaks |
| `KILROY_TAG_KEYS_FILE` | none | A file that holds those keys; use it instead of `KILROY_TAG_KEYS` |
| `KILROY_PHOTO_DIR` | none | Folder for photos, which `kilroy serve` creates if necessary |
| `KILROY_S3_ENDPOINT` | none | Address of an S3-compatible service, such as `https://s3.eu-central-1.amazonaws.com`, to keep photos there instead |
| `KILROY_S3_BUCKET` | none | Name of the bucket. It must exist |
| `KILROY_S3_ACCESS_KEY_ID`, `KILROY_S3_SECRET_ACCESS_KEY` | none | Keys that may read, write and delete objects in the bucket |
| `KILROY_S3_REGION` | `us-east-1` | Region of the bucket |
| `KILROY_SMTP_ADDR` | none | Host and port of the mail server for email alerts, such as `smtp.example.com:587` |
| `KILROY_SMTP_FROM` | none | Address that emails come from, such as `Kilroy Fleet <kilroy@example.com>`. Required with a mail server |
| `KILROY_SMTP_SECURITY` | `starttls` | `starttls`, `tls` for a server that encrypts from the start, usually on port 465, or `none` |
| `KILROY_SMTP_USERNAME`, `KILROY_SMTP_PASSWORD` | none | Sign-in for the mail server, if it needs one. Not allowed with `none`, which would show the password to others |
| `KILROY_WEBHOOK_ALLOWED_NETWORKS` | none | Private networks that webhooks may lead to, such as `10.20.0.0/16` |
| `KILROY_OIDC_ALLOWED_NETWORKS` | none | Private networks where the sign-in provider for work accounts may be, such as `10.20.0.0/16` |

Behind a reverse proxy, set `KILROY_TRUSTED_PROXIES`. Repeated wrong passwords from one address are blocked for up to 15 minutes, and without this setting everyone seems to share the proxy's address.

An admin connects a provider for work accounts in the dashboard, under “Sign-in”. It must support OpenID Connect, use HTTPS, and say which email addresses are verified. To certify repairs, people who use a work account also need a provider that sends `auth_time`.

A password link works once, for 24 hours. It opens a page of the dashboard, so `kilroy serve` must be running.

In `KILROY_TAG_KEYS`, a version is a number from 1 to 255. A key is 64 random hex characters, such as the output of `openssl rand -hex 32`. Keep a copy somewhere safe: without the key that a tag was written with, its codes cannot be checked, and it must be written again.

`kilroy serve` needs either `KILROY_PHOTO_DIR` or the `KILROY_S3` settings. Photos are part of the inspection records, so they are part of `kilroy backup`. Do not make the bucket public, and do not let a web server share the folder: `kilroy serve` shows photos only to signed-in users.

Without a mail server, everything works except email alerts, and events from that time are not sent later. An email that could have been sent just before a crash is not sent again, so that nobody gets it twice; the log then names it.

[Webhooks](docs/WEBHOOKS.md) tell other systems about events. Their secrets are in the database, because the server signs with them, so keep its backups private.

`kilroy migrate` creates a Postgres role named `kilroy_app`, so the user in `KILROY_DATABASE_URL` must be allowed to create roles. The other commands switch to that role, which can add audit entries but not change or delete them.

`/healthz` answers while the server runs. `/readyz` fails while Postgres is down or migrations are pending.

## License

[AGPL-3.0 or later](LICENSE), except for the driver app in `mobile/`, which is [Apache-2.0](mobile/LICENSE) apart from its generated API client.
