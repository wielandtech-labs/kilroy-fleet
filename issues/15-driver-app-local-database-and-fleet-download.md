---
title: "Driver app: local database and fleet download"
milestone: "M1 Fleet setup and inspections"
labels: mobile, agent-ready
depends_on: 07, 09, 10, 14
---

## Goal

The app holds everything it needs to inspect a vehicle without signal.

## Context

- Spec: INS-8 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#07}}, {{#09}}, {{#10}}, {{#14}}

## Scope

- Add `GET /api/v1/sync/reference`, returning changes since a cursor: vehicles, published templates and active tags for the user's sites.
- Store it in SQLite with migrations, applied in one transaction.
- Sync on launch, on return to the app, and by pull to refresh; show the time of the last sync.
- Include deletions and retirements in the change feed.

## Out of scope

- Uploading inspections. Defects, which issue {{#29}} adds to this feed. Tag keys must never appear in it.

## Acceptance criteria

- [ ] An interrupted sync leaves the previous data usable.
- [ ] A test with 500 vehicles completes the first sync in under 10 seconds on the CI emulator.
- [ ] A template version used by an unfinished inspection is not removed from the phone.
- [ ] A contract test proves that no key or secret field is in the response.

## Verify

```sh
make check
```
