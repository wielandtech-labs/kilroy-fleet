---
title: "Email alerts and webhooks"
milestone: "M4 Oversight"
labels: server, web, agent-ready
depends_on: 31, 33
---

## Goal

The right people hear about problems without opening the dashboard.

## Context

- Spec: DSH-6 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#31}}, {{#33}}

## Scope

- Send email over SMTP for new safety defects, holds and missed inspections, chosen per user and site.
- Combine missed inspections into one message per site and deadline.
- Add signed webhooks for defect, certification, inspection and hold events, with retries and a delivery log.
- Write events to an outbox table in the same transaction as the change.

## Out of scope

- Text messages, push notifications or built-in connectors.

## Acceptance criteria

- [ ] A change that is rolled back sends nothing.
- [ ] One event sends one email per person, even after a worker crash and retry.
- [ ] Webhook addresses that resolve to private networks are refused unless the server's configuration allows them.
- [ ] Signature checking is documented with an example in Go and Python.

## Verify

```sh
make check
make test-integration
```
