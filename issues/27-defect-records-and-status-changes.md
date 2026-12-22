---
title: "Defect records and status changes"
milestone: "M3 Defects and repairs"
labels: server, compliance, agent-ready
depends_on: 16
---

## Goal

Every reported defect is tracked until it is dealt with.

## Context

- Spec: INS-5, INS-6; MNT-2, MNT-4; repair status table (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#16}}

## Scope

- Create a defect from each `defect` answer in the same transaction as the inspection.
- If the driver marked a problem as already reported, add an event to the open defect instead of making a new one.
- Store history as events, and enforce the status table in the contracts file in one place.
- Add endpoints to list, filter, change severity, assign, comment, record work, and reopen.
- Let managers create a defect without an inspection.
- Turn defects from existing M1 inspections into records with a migration or job.

## Out of scope

- Moving to `resolved`, which needs issue {{#28}}. Parts inventory.

## Acceptance criteria

- [ ] A test covers every allowed status change and every disallowed one.
- [ ] Current status always equals the result of replaying the events.
- [ ] Lowering severity from `safety` needs a manager or admin and a reason, and is audited.
- [ ] Two people changing one defect at once get a conflict error.

## Verify

```sh
make check
make test-integration
```
