---
title: "tagctl: write keys to NFC tags"
milestone: "M2 Secure NFC"
labels: server, hardware, security, agent-ready
depends_on: 08, 14, 22
---

## Goal

A fleet or installer can turn blank tags into Kilroy tags with a USB reader.

## Context

- Spec: Architecture; rule 3 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#08}}, {{#14}}, {{#22}}

## Scope

- Build `tagctl` using PC/SC, with commands `readers`, `provision`, `verify` and `reset`.
- `provision` authenticates, writes the tag address, turns on UID, counter and code mirroring, replaces all five default keys, and registers the tag with the server.
- Add a batch mode that waits for the next tag and saves progress, plus a dry run.
- Put the tag protocol behind an interface, and add a simulator that covers the commands used.
- Take command details from NXP's NTAG 424 DNA data sheet and AN12196, citing the section in comments.

## Out of scope

- Writing tags from a phone. Permanently locking a tag.

## Acceptance criteria

- [ ] Tests with the simulator cover success and a tag removed at each step.
- [ ] A half-written tag can be recovered by running `provision` again.
- [ ] `verify` reads a finished tag twice, and both codes pass with different counters.
- [ ] Keys are never printed.
- [ ] The pull request is marked for a maintainer to confirm with a real tag and reader.

## Verify

```sh
make check
make test-integration
```
