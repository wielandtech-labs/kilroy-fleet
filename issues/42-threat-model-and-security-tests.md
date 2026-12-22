---
title: "Threat model and security tests"
milestone: "M5 Pilot release"
labels: security, test, agent-ready
depends_on: 26, 37, 38, 40, 41
---

## Goal

Known ways to cheat or break in are written down and tested.

## Context

- Spec: Proof of presence; rules that must always hold (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#26}}, {{#37}}, {{#38}}, {{#40}}, {{#41}}

## Scope

- Write `docs/THREAT_MODEL.md` covering cheating drivers, dishonest certifiers, stolen phones, outsiders and other orgs.
- For each threat, state what stops it, what only reveals it, and what is not covered.
- Add tests that attack the API: org crossing, role crossing, replays, changed records, oversized uploads and tampered scans.
- Add dependency, secret and container scanning to CI.

## Out of scope

- Fixing large findings here; open an issue for each.

## Acceptance criteria

- [ ] Every threat points to a test or is listed as an accepted gap.
- [ ] The gaps include tags moved into the cab, saved taps from a modified app, and tapping without looking.
- [ ] A generated test tries every endpoint that takes an ID with another org's ID.

## Verify

```sh
make check
```
