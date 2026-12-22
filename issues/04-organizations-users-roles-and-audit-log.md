---
title: "Organizations, users, roles and audit log"
milestone: "M0 Foundation and tag test"
labels: server, agent-ready
depends_on: 03
---

## Goal

Store who people are and record what they change.

## Context

- Spec: Product spec: roles; rules 1 and 7 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#03}}

## Scope

- Add tables for orgs, users, user roles and extra permissions, and an append-only `audit_entries` table.
- Add `internal/audit` with a function that writes an entry inside the caller's transaction.
- Add admin endpoints to list, create, edit and deactivate users.
- Add `kilroy admin create`, which creates the first org and admin.
- Revoke UPDATE and DELETE on `audit_entries` from the application database role.

## Out of scope

- Sign-in, which is issue {{#05}}. A public sign-up page.

## Acceptance criteria

- [ ] A user can hold several roles.
- [ ] The last active admin cannot be deactivated or lose the admin role.
- [ ] Trying to update an audit entry as the application role fails in an integration test.
- [ ] Audit entries record actor, action, target, time, and before and after values, without secrets.

## Verify

```sh
make check
make test-integration
```
