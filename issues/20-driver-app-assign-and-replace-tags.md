---
title: "Driver app: assign and replace tags"
milestone: "M1 Fleet setup and inspections"
labels: mobile, agent-ready
depends_on: 14, 15
---

## Goal

An admin can tag a truck while standing next to it.

## Context

- Spec: FLT-7 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#14}}, {{#15}}

## Scope

- Add an admin-only mode: pick a vehicle, pick a zone, scan a tag, confirm.
- Show progress by zone and allow a tag to be replaced with a reason.
- Require a connection, since assignments must not conflict.

## Out of scope

- Writing keys to NFC chips.

## Acceptance criteria

- [ ] Scanning a tag that is in use elsewhere shows where, and asks before moving it.
- [ ] Users without the admin role cannot see the mode, and the server refuses them.
- [ ] A vehicle with five zones can be tagged without leaving the flow.

## Verify

```sh
make check
```
