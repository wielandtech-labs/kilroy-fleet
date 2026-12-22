---
title: "Heavy equipment: tag test and rule review"
milestone: "M6 Heavy equipment (stretch)"
labels: needs-human, hardware, compliance
depends_on: 08
---

## Goal

Know whether tags survive on heavy equipment, and which rules its templates should follow.

## Context

- Spec: Off-road equipment; Stretch types (`docs/SPEC.md`)
- Blocked by: {{#08}}

## Scope

- Mount the tag chosen in issue {{#08}}, and one more rugged type, on an excavator, a wheel loader and a dozer.
- Leave them on for four weeks of normal work, including mud, vibration and pressure washing.
- Note which places can be reached safely from the ground, and with the attachment lowered.
- Review OSHA 29 CFR 1926 and MSHA 30 CFR 56 and 57 for inspection and record rules, with a qualified person.

## Out of scope

- Code changes. State mining rules.

## Acceptance criteria

- [ ] Results are in `docs/field-tests/equipment.md`, with failures, photos and recommended tag places.
- [ ] `docs/rules/equipment.md` lists each rule, which machines it covers, the timing, and the record and retention needed.
- [ ] No recommended place asks someone to climb or stand under a raised attachment.
