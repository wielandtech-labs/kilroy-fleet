---
title: "Starter templates for four vehicle types"
milestone: "M1 Fleet setup and inspections"
labels: server, compliance, agent-ready
depends_on: 10
---

## Goal

A new fleet can start from sensible templates.

## Context

- Spec: FLT-2; starter type table (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#10}}

## Scope

- Write pre-trip and post-trip templates for tractor, trailer, straight truck and bus as versioned YAML files, using the zones in the spec.
- Link components to the FMCSA items, and mark items that do not apply, such as a horn on a trailer.
- Load them as drafts during org setup, and add an endpoint to import one later.
- Write short, original instructions; do not copy text from a CDL manual or a commercial product.

## Out of scope

- Automatic publishing. School bus or state-specific items.

## Acceptance criteria

- [ ] Every starter template passes the coverage check.
- [ ] A schema test validates the YAML files.
- [ ] A test proves that running the loader twice makes no duplicates.
- [ ] The pull request lists each component by zone so a person who knows trucks can review it.

## Verify

```sh
make check
make test-integration
```
