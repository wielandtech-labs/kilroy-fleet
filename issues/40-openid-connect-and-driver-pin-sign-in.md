---
title: "OpenID Connect and driver PIN sign-in"
milestone: "M5 Pilot release"
labels: server, web, mobile, security, agent-ready
depends_on: 05, 07
---

## Goal

Office staff use their work account, and drivers sign in quickly.

## Context

- Spec: Architecture: Sign-in (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#05}}, {{#07}}

## Scope

- Add OpenID Connect with PKCE for one provider per org, linked to users by verified email on first use.
- Let an org require it for chosen roles, while one emergency admin keeps a password.
- Let drivers sign in with a code and PIN on a phone that an admin has enrolled.
- Allow several drivers to share one enrolled phone, keeping their unsent work separate.
- Limit PIN attempts per device and per user.

## Out of scope

- SAML, SCIM or creating users automatically.

## Acceptance criteria

- [ ] A PIN does not work on a phone that is not enrolled.
- [ ] A driver who signed in on this phone before can sign in offline, for a limited period that the org can set.
- [ ] Work queued by driver A is still submitted as driver A after driver B signs in.
- [ ] Tests cover wrong issuer, audience, nonce and expired tokens.

## Verify

```sh
make check
make test-integration
```
