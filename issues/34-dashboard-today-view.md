---
title: "Dashboard: Today view"
milestone: "M4 Oversight"
labels: web, server, agent-ready
depends_on: 06, 24, 31, 33
---

## Goal

A manager knows what needs attention within a few seconds.

## Context

- Spec: DSH-1 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#06}}, {{#24}}, {{#31}}, {{#33}}

## Scope

- Add one endpoint for the page, filtered by site.
- Show missed and late inspections, vehicles that must not be operated, open safety defects, and unverified or rejected zones, in that order.
- Link each number to the matching filtered list.
- Refresh every minute while the page is visible, and show when it last updated.

## Out of scope

- Charts, driver rankings, or time per zone.

## Acceptance criteria

- [ ] Each number equals the length of the list it opens, proven by a test.
- [ ] A day with no problems has a clear empty state that does not claim compliance.
- [ ] The endpoint's measured time with 1,000 vehicles and a year of data is in the pull request, with its query plan.

## Verify

```sh
make check
make test-integration
```
