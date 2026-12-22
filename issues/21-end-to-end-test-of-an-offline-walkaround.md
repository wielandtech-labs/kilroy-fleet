---
title: "End-to-end test of an offline walkaround"
milestone: "M1 Fleet setup and inspections"
labels: test, mobile, server, agent-ready
depends_on: 12, 13, 19, 20
---

## Goal

Prove the M1 milestone and keep it proven.

## Context

- Spec: M1 completion test (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#12}}, {{#13}}, {{#19}}, {{#20}}

## Scope

- Add a scripted test in CI: load a sample fleet, publish a template, sync a phone, go offline, inspect a tractor and trailer, reconnect, and check the server.
- Run it on an Android emulator with Maestro or a similar tool, using a fake scanner that is absent from release builds.
- Add `make seed`, which creates a realistic sample fleet for development.

## Out of scope

- Real NFC hardware, or iOS in CI.

## Acceptance criteria

- [ ] The test fails if an inspection is lost, doubled or changed.
- [ ] A release build contains no fake scanner, checked in CI.
- [ ] Failure output includes screenshots and server logs.

## Verify

```sh
make check
make test-integration
```
