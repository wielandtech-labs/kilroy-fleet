---
title: "Mechanic queue and repair screens"
milestone: "M3 Defects and repairs"
labels: web, agent-ready
depends_on: 06, 28
---

## Goal

A mechanic can work through defects from a phone or shop tablet.

## Context

- Spec: MNT-1, MNT-2, MNT-3 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#06}}, {{#28}}

## Scope

- Add a queue with safety defects first and then oldest, filtered by site, status and "assigned to me".
- Add a defect page with the report, photos, history and earlier defects on the same component.
- Record work, parts, labor hours, meter reading and photos; start, pause and resume with one tap.
- Add the certification step with its statement shown in full.

## Out of scope

- A native mechanic app, parts stock or purchasing.

## Acceptance criteria

- [ ] A Playwright test takes a defect from open to resolved at 390 px wide.
- [ ] The certify button is absent without the permission, with a line saying who can certify.
- [ ] Closing the page by accident does not lose typed notes.
- [ ] All actions work by keyboard and meet WCAG 2.1 AA contrast.

## Verify

```sh
make check
```
