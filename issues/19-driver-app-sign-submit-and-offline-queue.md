---
title: "Driver app: sign, submit and offline queue"
milestone: "M1 Fleet setup and inspections"
labels: mobile, agent-ready
depends_on: 16, 17, 18
---

## Goal

Finished inspections always reach the server, once.

## Context

- Spec: INS-7, INS-8 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#16}}, {{#17}}, {{#18}}

## Scope

- Add a review screen that lists defects and unverified zones, then a signature with the exact statement shown.
- Add a queue in SQLite that uploads photos and then the inspection, retrying with increasing delays.
- Show each item as waiting, sending, sent or needs attention.
- Keep an item that the server refuses, with its reason and a way to share a diagnostic file with an admin.

## Out of scope

- Editing after submit; only amendments are allowed.

## Acceptance criteria

- [ ] Tests cover airplane mode, a dropped connection after the server has saved, a restart during upload, and an expired session.
- [ ] Unsent work is never deleted automatically or by signing out.
- [ ] Submitting offline takes one tap and gives clear confirmation that it is saved on the phone.
- [ ] A walkaround with a tractor and two trailers produces three inspections.

## Verify

```sh
make check
```
