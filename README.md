# Kilroy Fleet

Self-hosted, open source vehicle inspections with proof that the driver visited each zone.

The project is at an early stage: this repository holds the plan, the base of the server, and an empty dashboard and driver app.

| File | Purpose |
| --- | --- |
| [docs/SPEC.md](docs/SPEC.md) | What the product does, and why |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Milestones, issues and what each one needs first |
| [docs/CONTRACTS.md](docs/CONTRACTS.md) | Shared names, verdict rules and status changes |
| [AGENTS.md](AGENTS.md) | Instructions for coding agents |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to build, test and submit a change |
| [SECURITY.md](SECURITY.md) | How to report a security problem |
| [issues/](issues/) | One file per GitHub issue |

## Issues

The [GitHub issues](../../issues) were created from the files in `issues/` by `scripts/create_issues.py`. GitHub is now the source of truth; the files record the original plan.

Start with "Repository scaffold, licenses and CI". The field test of NFC tags on a real truck can run at the same time and needs a person.

## Run the server

| Command | Does |
| --- | --- |
| `kilroy migrate` | Updates the database |
| `kilroy admin create --org "Example Freight" --name "Dana Reyes" --email dana@example.com` | Adds the first organization and its first admin, once |
| `kilroy serve` | Runs the server |

They read their settings from environment variables:

| Variable | Default | Meaning |
| --- | --- | --- |
| `KILROY_DATABASE_URL` | none, required | Postgres address, such as `postgres://user:password@host:5432/kilroy` |
| `KILROY_LISTEN_ADDR` | `127.0.0.1:8080` | Address and port to listen on; `:8080` means every address |
| `KILROY_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `KILROY_TAG_KEYS` | none | Master keys for secure tags, written `version:key` and separated by commas or line breaks |
| `KILROY_TAG_KEYS_FILE` | none | A file that holds those keys; use it instead of `KILROY_TAG_KEYS` |

A version is a number from 1 to 255. A key is 64 random hex characters, such as the output of `openssl rand -hex 32`. Keep a copy somewhere safe: without the key that a tag was written with, its codes cannot be checked, and it must be written again.

`kilroy migrate` creates a Postgres role named `kilroy_app`, so the user in `KILROY_DATABASE_URL` must be allowed to create roles. The other commands switch to that role, which can add audit entries but not change or delete them.

`/healthz` answers while the server runs. `/readyz` fails while Postgres is down or migrations are pending.

## License

[AGPL-3.0 or later](LICENSE), except for the driver app in `mobile/`, which is [Apache-2.0](mobile/LICENSE) apart from its generated API client.
