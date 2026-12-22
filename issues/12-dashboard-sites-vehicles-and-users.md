---
title: "Dashboard: sites, vehicles and users"
milestone: "M1 Fleet setup and inspections"
labels: web, agent-ready
depends_on: 06, 09
---

## Goal

Admins can manage the fleet and its people in the browser.

## Context

- Spec: FLT-1; roles (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#06}}, {{#09}}

## Scope

- Add list, create, edit and retire screens for sites and vehicles, with search and filters.
- Add CSV import with a preview of the dry run before saving.
- Add user management: roles, the certify permission, deactivation, reset links and device revocation.
- Add an app enrollment QR code page.

## Out of scope

- Templates, tags or schedules.

## Acceptance criteria

- [ ] Import errors are shown beside the matching row.
- [ ] A Playwright test adds a site, imports vehicles and creates a driver.
- [ ] Managers can view vehicles but cannot change users.

## Verify

```sh
make check
```
