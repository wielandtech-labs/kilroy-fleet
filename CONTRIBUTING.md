# Contributing

You need Go, Node, Docker, Git and `make`. The Makefile fetches every other tool at a pinned version.

| Command | Does |
| --- | --- |
| `make check` | Generated-code check, license headers, lint, types and unit tests |
| `make test-integration` | Server tests against a real Postgres in a container |
| `make generate` | Rebuilds generated code |
| `make dev` | Runs Postgres, the server and the dashboard |

[AGENTS.md](AGENTS.md) has the working rules. They apply to people as well as coding agents.

## Sign off your commits

Every commit needs a `Signed-off-by` line with your real name and email address. With it you certify the [Developer Certificate of Origin](https://developercertificate.org/): that you wrote the change, or otherwise have the right to submit it under the license that covers the file.

```sh
git commit --signoff
```

## Licenses

| Path | License | Header |
| --- | --- | --- |
| `mobile/` | [Apache-2.0](mobile/LICENSE) | `SPDX-License-Identifier: Apache-2.0` |
| Everything else | [AGPL-3.0](LICENSE) | `SPDX-License-Identifier: AGPL-3.0-only` |

Put the header in a comment within the first five lines of every source file. Never copy code from `server/` or `web/` into `mobile/`.
