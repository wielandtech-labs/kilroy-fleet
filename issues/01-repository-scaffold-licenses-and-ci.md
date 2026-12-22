---
title: "Repository scaffold, licenses and CI"
milestone: "M0 Foundation and tag test"
labels: infra, agent-ready
depends_on: none
---

## Goal

An agent can clone the repo, run one command, and know whether its change is sound.

## Context

- Spec: Architecture (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: nothing

## Scope

- Create the layout in `AGENTS.md`, with a Go module in `server/`, a Vite React TypeScript app in `web/`, and an Expo TypeScript app in `mobile/`, each with one passing test.
- Add AGPL-3.0 at the root and Apache-2.0 in `mobile/LICENSE`, with SPDX headers checked in CI.
- Add a root `Makefile` with every command listed in `AGENTS.md`.
- Add GitHub Actions that run `make check` and `make test-integration` on pull requests, with dependency caching.
- Add `CONTRIBUTING.md` with a DCO sign-off rule, `SECURITY.md`, and issue and pull request templates.

## Out of scope

- Product features, release builds, or app store setup.

## Acceptance criteria

- [ ] `make check` passes on a fresh clone with only Go, Node and Docker installed.
- [ ] CI fails when a file has a wrong license header.
- [ ] CI fails when generated files are out of date.

## Verify

```sh
make check
```
