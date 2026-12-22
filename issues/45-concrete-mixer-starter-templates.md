---
title: "Concrete mixer starter templates"
milestone: "M6 Heavy equipment (stretch)"
labels: server, compliance, agent-ready
depends_on: 11, 18
---

## Goal

A ready-mix fleet can start without building templates from nothing.

## Context

- Spec: Stretch types; FLT-2 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#11}}, {{#18}}

## Scope

- Add pre-trip and post-trip YAML templates for a concrete mixer, based on the straight truck zones.
- Add zones for drum and hopper, chutes, and rear controls and water system.
- Use the `fmcsa_396` rule set, since the mixer is a road truck, and keep mixer-only components outside the 11 items.

## Out of scope

- Batch plant, load ticket or concrete quality features. Other vocational trucks.

## Acceptance criteria

- [ ] The templates pass the coverage check and the schema test from issue {{#11}}.
- [ ] An end-to-end test inspects a mixer and reports a defect on a chute.
- [ ] The pull request lists each component by zone for review by someone who knows mixers.

## Verify

```sh
make check
make test-integration
```
