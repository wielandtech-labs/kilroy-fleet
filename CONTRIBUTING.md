# Contributing

You need Go, Node, Docker, Git and `make`. The Makefile fetches every other tool at a pinned version.

| Command | Does |
| --- | --- |
| `make check` | Generated-code check, license headers, lint, types and unit tests |
| `make test-integration` | Server tests against a real Postgres in a container |
| `make generate` | Rebuilds generated code |
| `make dev` | Runs Postgres, the server and the dashboard |

[AGENTS.md](AGENTS.md) has the working rules. They apply to people as well as coding agents.

## Submit a change

Open a pull request against `main`, with one issue per pull request. By opening it, you agree that your change is licensed under the license that covers each file, as listed below.

## Licenses

| Path | License | Header |
| --- | --- | --- |
| `mobile/`, except `mobile/api/client.gen.ts` | [Apache-2.0](mobile/LICENSE) | `SPDX-License-Identifier: Apache-2.0` |
| Everything else | [AGPL-3.0 or later](LICENSE) | `SPDX-License-Identifier: AGPL-3.0-or-later` |

Put the header in a comment within the first five lines of every source file. Never copy code from `server/` or `web/` into `mobile/`.
