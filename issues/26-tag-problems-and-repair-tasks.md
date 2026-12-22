---
title: "Tag problems and repair tasks"
milestone: "M2 Secure NFC"
labels: server, web, mobile, agent-ready
depends_on: 14, 24
---

## Goal

Broken tags get replaced instead of becoming an excuse.

## Context

- Spec: INS-4; Proof of presence (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#14}}, {{#24}}

## Scope

- Open a tag repair task when a driver reports a missing or unreadable tag; join repeat reports into one task.
- Show open tasks in the dashboard with vehicle, zone, photo, age and number of reports.
- Close a task when a new tag is assigned to that zone, or by hand with a reason.
- Show the share of unverified zones by vehicle for the last 30 days.

## Out of scope

- Ranking or scoring drivers.

## Acceptance criteria

- [ ] Five reports for one zone make one task with five reports.
- [ ] Assigning a new tag closes the task automatically.
- [ ] A tag problem never changes the vehicle's operating status.

## Verify

```sh
make check
make test-integration
```
