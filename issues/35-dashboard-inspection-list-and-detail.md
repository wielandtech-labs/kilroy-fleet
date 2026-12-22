---
title: "Dashboard: inspection list and detail"
milestone: "M4 Oversight"
labels: web, server, agent-ready
depends_on: 24, 33
---

## Goal

A manager can find any inspection and see why it was or was not verified.

## Context

- Spec: DSH-2, DSH-3 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#24}}, {{#33}}

## Scope

- Add a list with filters for site, vehicle, driver, date, type, result and verification level, kept in the page address.
- Include missed inspections as rows when the filter allows it.
- Add a detail page with answers by zone, photos, signatures, amendments, and each scan's method, time, verdict and reasons in plain words.
- Show phone time and server time, and explain any flag.

## Out of scope

- Editing a submitted inspection. Durations or time between zones; see the design limits.

## Acceptance criteria

- [ ] Every reason code has a plain-English sentence, checked by a test.
- [ ] A shared link opens the same filtered list for someone with access.
- [ ] A flag is worded as something to check, not as an accusation.

## Verify

```sh
make check
make test-integration
```
