---
title: "Sites, vehicle types and vehicles"
milestone: "M1 Fleet setup and inspections"
labels: server, agent-ready
depends_on: 05
---

## Goal

Admins can describe their fleet.

## Context

- Spec: FLT-1, FLT-2 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#05}}

## Scope

- Add tables and endpoints for sites (with IANA time zone), vehicle types and vehicles.
- Vehicles have unit number, type, site, VIN or serial number, optional plate, meter unit (miles, kilometers or hours) and status of active or retired.
- Vehicle types set their allowed inspection types and a `rule_set`; see the contracts file.
- Add CSV import with a dry-run mode that reports errors by row, and CSV export in the same format.
- Check VIN length and characters only when a VIN is given; treat a failed check digit as a warning.

## Out of scope

- Schedules, tags or templates.

## Acceptance criteria

- [ ] Unit numbers are unique among active vehicles in an org.
- [ ] A vehicle with inspections can be retired but not deleted.
- [ ] A machine with a serial number, no VIN, no plate and an hour meter can be saved.
- [ ] An import with one bad row saves nothing and names the row and column.
- [ ] Importing the same file twice makes no second copy.
- [ ] CSV export neutralizes cells that a spreadsheet would run as a formula.

## Verify

```sh
make check
make test-integration
```
