---
title: "Repair certification and signatures"
milestone: "M3 Defects and repairs"
labels: server, compliance, security, agent-ready
depends_on: 27
---

## Goal

A defect is resolved only by a signed statement from an authorized person.

## Context

- Spec: MNT-3, MNT-4; § 396.11(a)(3) (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#27}}

## Scope

- Add `POST /api/v1/defects/{id}/certifications` with a kind, statement version, and a reason when repair was unnecessary.
- Require the `certify_repairs` permission and a recent password or PIN check.
- Store the signature as described in the contracts file, and move the defect to `resolved` in the same transaction.
- Keep earlier certifications when a defect is reopened.
- Add an endpoint that checks a stored signature against the record.

## Out of scope

- Drawn signatures as the only proof of identity. Outside signing services.

## Acceptance criteria

- [ ] No other code path can set `resolved`, proven by a test.
- [ ] Changing a certified record directly in the database makes the signature check fail.
- [ ] A user without the permission gets 403, even as a mechanic.
- [ ] The exact statement the signer saw can be shown later, even after the wording changes.

## Verify

```sh
make check
make test-integration
```
