---
title: "Legal review and 30-day pilot"
milestone: "M5 Pilot release"
labels: needs-human
depends_on: 08, 41, 42, 43
---

## Goal

Confirm that the product is safe to release and works for a real fleet.

## Context

- Spec: Design limits; M5 completion test (`docs/SPEC.md`)
- Blocked by: {{#08}}, {{#41}}, {{#42}}, {{#43}}

## Scope

- Complete the legal review of the design and name before the public release.
- Find a fleet; none is lined up yet. Start looking during M1.
- Run a 30-day pilot with that fleet, with paper or its current system still running beside it.
- Track scan failures, unverified zones, sync problems, missed-inspection errors and support questions.
- Interview at least three drivers, one mechanic and the fleet manager.

## Out of scope

- Replacing the fleet's official records during the pilot.

## Acceptance criteria

- [ ] The review is complete and any advice is reflected in the design limits.
- [ ] No inspection was lost or doubled.
- [ ] Findings are written up, with an issue for each problem and a decision on release.
