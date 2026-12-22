---
title: "Server skeleton with Postgres and test harness"
milestone: "M0 Foundation and tag test"
labels: server, agent-ready
depends_on: 01, 02
---

## Goal

Provide the base that every server issue builds on.

## Context

- Spec: Architecture (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#01}}, {{#02}}

## Scope

- Add `kilroy serve` and `kilroy migrate`, configured only by environment variables, failing at startup with a clear message when one is invalid.
- Set up chi, pgx, sqlc, goose migrations, and River for background jobs.
- Add structured JSON logs with request IDs, `/healthz` and `/readyz`, and graceful shutdown.
- Add an integration test helper that gives each test an isolated, migrated database.
- Add an injectable clock; no code outside it may call `time.Now`.

## Out of scope

- Sign-in or business tables.

## Acceptance criteria

- [ ] `GET /api/v1/meta` works against a real database in an integration test.
- [ ] `/readyz` fails while migrations are pending or Postgres is down.
- [ ] A lint rule blocks `time.Now` outside the clock package.

## Verify

```sh
make check
make test-integration
```
