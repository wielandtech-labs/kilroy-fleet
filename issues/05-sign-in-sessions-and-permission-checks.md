---
title: "Sign-in, sessions and permission checks"
milestone: "M0 Foundation and tag test"
labels: server, security, agent-ready
depends_on: 04
---

## Goal

Every request has a known user, org and set of permissions.

## Context

- Spec: Product spec: roles (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#04}}

## Scope

- Add email and password sign-in with Argon2id, password change, and admin-issued reset links.
- Use secure HTTP-only cookies with CSRF protection for the dashboard, and rotating refresh tokens tied to a device for the app.
- Add middleware that requires a role or permission, declared per operation.
- Limit repeated sign-in attempts by account and by address.
- Let a user list and revoke their devices, and let an admin revoke any device in the org.

## Out of scope

- OpenID Connect and driver PINs, which are issue {{#40}}.

## Acceptance criteria

- [ ] A test walks every API operation and fails if one declares no access rule.
- [ ] Reusing an old refresh token revokes that device's session.
- [ ] Requests for another org's records return 404, not 403.
- [ ] Deactivating a user ends their sessions by the next request.

## Verify

```sh
make check
make test-integration
```
