---
title: "Inspection templates with versions and FMCSA coverage check"
milestone: "M1 Fleet setup and inspections"
labels: server, compliance, agent-ready
depends_on: 09
---

## Goal

Admins define what is inspected where, and old inspections keep the version they used.

## Context

- Spec: FLT-3, FLT-4, FLT-5, FLT-6 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#09}}

## Scope

- Add templates per vehicle type and inspection type, with drafts, published versions, ordered zones and ordered components.
- Components hold name, instructions, allowed answers, photo rule, default severity and an optional link to one or more of the 11 FMCSA items.
- Mark each zone as requiring a scan or not.
- For vehicle types with the `fmcsa_396` rule set, add a coverage function that lists FMCSA items with no component, honoring items marked not applicable with a reason.
- Add endpoints to create a draft from a version, edit it, check coverage and publish it.

## Out of scope

- The editor screen, which is issue {{#13}}.

## Acceptance criteria

- [ ] Published versions cannot change; an integration test tries through the API and through SQL as the application role.
- [ ] Zones and components keep stable IDs from one version to the next.
- [ ] A type with rule set `none` publishes without an FMCSA check or any FMCSA wording.
- [ ] Publishing with uncovered items needs an explicit confirmation, which is written to the audit log.
- [ ] Two people editing one draft get a conflict error, not a silent overwrite.

## Verify

```sh
make check
make test-integration
```
