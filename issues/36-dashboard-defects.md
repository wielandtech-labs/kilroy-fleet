---
title: "Dashboard: defects"
milestone: "M4 Oversight"
labels: web, agent-ready
depends_on: 28, 31
---

## Goal

A manager can see pending and fixed defects across the fleet.

## Context

- Spec: DSH-4 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#28}}, {{#31}}

## Scope

- Add a list with Pending and Fixed tabs, plus filters for site, vehicle, severity, status, component and age.
- Add a vehicle page with status, open defects, inspection history and repair history.
- Allow assigning several defects at once.

## Out of scope

- The mechanic's working screens, which are issue {{#30}}.

## Acceptance criteria

- [ ] Fixed defects show who certified them, when, and the statement.
- [ ] Reopened defects appear under Pending with their earlier certification visible.
- [ ] Counts match the Today view for the same filters.

## Verify

```sh
make check
```
