---
title: "Match inspections and mark missed ones"
milestone: "M4 Oversight"
labels: server, agent-ready
depends_on: 32
---

## Goal

Missing inspections appear without anyone looking for them.

## Context

- Spec: MIS-2, MIS-3 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#32}}

## Scope

- Match submitted inspections to expected ones by vehicle, type and local day of completion.
- Move rows through `due`, `done`, `late` and `missed` with a job that runs at least every 5 minutes.
- Turn `missed` into `done` or `late` when an inspection finished on time syncs later, and record the change.
- Let managers excuse a row with a reason, and undo it.

## Out of scope

- Sending alerts, which is issue {{#38}}.

## Acceptance criteria

- [ ] An inspection finished before the deadline but synced the next day ends as `done`, with its sync delay visible.
- [ ] Extra inspections are kept and never counted as errors.
- [ ] Each change of status is stored with its cause.
- [ ] Tests drive the clock; none wait in real time.

## Verify

```sh
make check
make test-integration
```
