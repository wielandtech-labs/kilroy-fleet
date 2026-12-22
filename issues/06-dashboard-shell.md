---
title: "Dashboard shell"
milestone: "M0 Foundation and tag test"
labels: web, agent-ready
depends_on: 02, 05
---

## Goal

Provide the frame for all web screens.

## Context

- Spec: Dashboard (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#02}}, {{#05}}

## Scope

- Add sign-in, sign-out, role-based navigation, an org header and not-found and error pages.
- Set up routing, data fetching with the generated client, a translation file and form validation.
- Add shared components: table with paging and filters, form fields, dialog, status badge, empty state and notifications.
- Embed the built files in the Go binary with correct caching headers.

## Out of scope

- Feature screens.

## Acceptance criteria

- [ ] Mechanics and managers see only navigation for their roles.
- [ ] Every shared component works by keyboard and passes an automated axe check.
- [ ] Pages work at 360 px and 1440 px wide.
- [ ] The Go binary alone serves the dashboard, including on a deep link reload.

## Verify

```sh
make check
```
