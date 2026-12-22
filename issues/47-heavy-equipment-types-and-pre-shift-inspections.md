---
title: "Heavy equipment types and pre-shift inspections"
milestone: "M6 Heavy equipment (stretch)"
labels: server, web, mobile, compliance, agent-ready
depends_on: 29, 33, 45, 46
---

## Goal

Yellow iron can be inspected with the same workflow as trucks.

## Context

- Spec: Off-road equipment; Stretch types (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#29}}, {{#33}}, {{#45}}, {{#46}}

## Scope

- Add starter types and templates for excavator, wheel loader and dozer, using the `pre_shift` inspection type.
- Let a schedule expect more than one pre-shift inspection per day, one for each named shift.
- Require a meter reading in hours at the start of an inspection for hour-meter machines.
- Add rule sets for the rules listed in `docs/rules/equipment.md`, with their own coverage lists and retention floors.
- Use the word "operator" instead of "driver" for these types.

## Out of scope

- Preventive maintenance by hours, telematics or operator certification tracking.

## Acceptance criteria

- [ ] An end-to-end test inspects an excavator on two shifts in one day and reports the second one missing.
- [ ] No FMCSA wording appears on screens or PDFs for these types.
- [ ] A meter reading lower than the last one gives a warning but does not block the inspection.
- [ ] Existing truck tests pass unchanged.

## Verify

```sh
make check
make test-integration
```
