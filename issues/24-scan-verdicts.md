---
title: "Scan verdicts"
milestone: "M2 Secure NFC"
labels: server, security, agent-ready
depends_on: 16, 22
---

## Goal

Every zone scan has a clear, explainable verdict.

## Context

- Spec: Proof of presence; rules 4, 5 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#16}}, {{#22}}

## Scope

- Create `internal/verdict` with a pure function that applies the contract rules in order and returns a verdict, reasons and flags.
- Run it when an inspection is accepted, replacing the M1 QR-only logic, and accept `nfc_secure`.
- Store used counters with a database constraint, so that two requests cannot both claim one.
- Add the inspection-level verification result.
- Add `kilroy verdicts recompute`, which recalculates from raw data and reports differences before saving them.

## Out of scope

- Any rule or flag based on how long an inspection took; see the design limits.

## Acceptance criteria

- [ ] A table test covers every contract rule and flag, including combinations.
- [ ] Two offline phones syncing in reverse order both get `strong`, not `rejected`.
- [ ] Uploading one inspection twice does not count as a replay of itself.
- [ ] A copied tap sent under a second scan ID is `rejected` with `replay`.
- [ ] Recomputing unchanged data changes nothing.

## Verify

```sh
make check
make test-integration
```
