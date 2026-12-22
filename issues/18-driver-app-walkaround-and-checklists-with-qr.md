---
title: "Driver app: walkaround and checklists with QR"
milestone: "M1 Fleet setup and inspections"
labels: mobile, agent-ready
depends_on: 15
---

## Goal

A driver can walk around a truck and trailer and record every zone.

## Context

- Spec: INS-1, INS-3, INS-4, INS-5, INS-9 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#15}}

## Scope

- Start by scanning any tag or searching by unit number; choose one of the inspection types that the vehicle type allows; add up to three trailers where the type is a tractor or truck.
- Show zones as a list with done, not done and defect states.
- Scan a zone's QR code to open its checklist. A starting scan counts for its zone.
- Add a "Can't scan" path with a reason and a photo from the live camera, not the gallery.
- Record answers, notes and photos, saving every change to SQLite at once.
- Put scanning behind a `ZoneScanner` interface so that NFC can be added in issue {{#25}}.

## Out of scope

- Signing and upload, which are issue {{#19}}. Minimum times, timers or a vehicle picture.

## Acceptance criteria

- [ ] Closing the app at any step and reopening it returns to the same place with nothing lost.
- [ ] Scanning a tag from the wrong zone or vehicle says which one it is and records nothing for the current zone.
- [ ] All targets are at least 48 px, text supports 200% scaling, and the screens are readable in dark mode.
- [ ] The "Can't scan" path never blocks the checklist.

## Verify

```sh
make check
```
