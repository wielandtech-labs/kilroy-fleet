---
title: "Dashboard: template editor"
milestone: "M1 Fleet setup and inspections"
labels: web, agent-ready
depends_on: 06, 10, 11
---

## Goal

An admin can define zones and components without help.

## Context

- Spec: FLT-3, FLT-4, FLT-5, FLT-6 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#06}}, {{#10}}, {{#11}}

## Scope

- Add an editor with zones as an ordered list, and components as an ordered list inside each zone.
- Support drag and keyboard reordering, moving a component between zones, and duplicating one.
- Show the FMCSA coverage result as the admin edits, naming each uncovered item.
- Add a phone-width preview, a version list, a comparison with the previous version, and publish.

## Out of scope

- A picture or map of the vehicle; see the design limits.

## Acceptance criteria

- [ ] A Playwright test builds a template from nothing and publishes it.
- [ ] Leaving with unsaved changes asks first.
- [ ] Reordering works with only a keyboard.
- [ ] The publish dialog states how many vehicles the version affects.

## Verify

```sh
make check
```
