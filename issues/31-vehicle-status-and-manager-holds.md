---
title: "Vehicle status and manager holds"
milestone: "M3 Defects and repairs"
labels: server, web, mobile, agent-ready
depends_on: 27, 28
---

## Goal

Everyone sees the same answer about whether a vehicle is held.

## Context

- Spec: MNT-5; INS-9 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#27}}, {{#28}}

## Scope

- Calculate `vehicle_status` as defined in the contracts file.
- Let managers add and release a hold with a reason, both audited.
- Show the status on vehicle lists and pages, on the mechanic queue, and in the driver app.
- In the driver app, show a full-screen notice for `do_not_operate`, with the reasons.

## Out of scope

- Disabling the vehicle, or stopping a driver from recording an inspection on it.

## Acceptance criteria

- [ ] Releasing a hold does not clear a safety defect, and certifying a defect does not release a hold.
- [ ] Status changes in the same transaction as the event that caused it.
- [ ] Offline, the app adds defects the driver just reported and shows how old its data is.
- [ ] An inspection can still be submitted for a held vehicle.

## Verify

```sh
make check
make test-integration
```
