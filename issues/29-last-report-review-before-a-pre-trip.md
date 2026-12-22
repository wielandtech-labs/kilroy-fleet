---
title: "Last report review before a pre-trip"
milestone: "M3 Defects and repairs"
labels: server, mobile, compliance, agent-ready
depends_on: 19, 28
---

## Goal

The next driver sees what was reported and what was fixed.

## Context

- Spec: INS-2, INS-6; § 396.13 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#19}}, {{#28}}

## Scope

- Add an endpoint for a vehicle's latest defect report, its certifications and open defects, and include it in the offline download.
- Show it at the start of a pre-trip, and collect a signature when the last report listed defects.
- Let the driver mark an open defect as still present, which links to it.
- Move `resolved` defects to `closed` when the review is signed.
- Show the time of the last sync beside the review.

## Out of scope

- Filling in answers from earlier defects; the driver answers every component.

## Acceptance criteria

- [ ] No signature is requested when the last report listed no defects.
- [ ] A review signed offline against old data is kept, and the server records which report version the driver saw.
- [ ] A defect certified after the driver's last sync is not closed by that driver's signature.
- [ ] The app never says that the vehicle is safe.

## Verify

```sh
make check
make test-integration
```
