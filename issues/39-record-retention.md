---
title: "Record retention"
milestone: "M5 Pilot release"
labels: server, compliance, agent-ready
depends_on: 28, 33, 37
---

## Goal

Records are kept long enough, and no longer than the fleet wants.

## Context

- Spec: § 396.11(a)(4); other risks (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#28}}, {{#33}}, {{#37}}

## Scope

- Add an org setting for retention, with a floor above three months and "keep everything" as the default.
- Add a daily job that removes expired inspections with their photos, defects and signatures.
- Add legal holds for a vehicle or date range that stop removal.
- Show what the next run will remove, and log counts of what was removed.

## Out of scope

- Removing audit entries, or manual deletion of single inspections.

## Acceptance criteria

- [ ] The three-month minimum counts from the date the report was prepared and is tested at month ends.
- [ ] A defect and its certifications are never removed before the inspection that reported it, or while it is unresolved.
- [ ] Lowering the retention period needs a second confirmation that states how many records will go.
- [ ] A failed run can restart without leaving orphaned photos.

## Verify

```sh
make check
make test-integration
```
