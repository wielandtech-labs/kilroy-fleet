---
title: "Inspection schedules and expected inspections"
milestone: "M4 Oversight"
labels: server, agent-ready
depends_on: 16
---

## Goal

The system knows which inspections should happen.

## Context

- Spec: MIS-1, MIS-3, MIS-4 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#16}}

## Scope

- Add schedules for a site or vehicle: weekdays, inspection types, local deadline and grace period. A vehicle's schedule overrides its site's.
- Add exceptions: holidays for a site, and "not used" days for a vehicle.
- Create expected inspections for the next 7 days with a daily job that is safe to run again.
- Base each day on the site's time zone.

## Out of scope

- Dispatch, driver shifts or telematics.

## Acceptance criteria

- [ ] Running the job twice, or after two missed days, gives the same rows.
- [ ] Tests cover both daylight saving changes and sites in two time zones.
- [ ] Changing a schedule leaves past rows and today's rows untouched.
- [ ] Retired vehicles get no new rows.

## Verify

```sh
make check
make test-integration
```
