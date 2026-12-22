---
title: "Field test: NFC tags on a real truck"
milestone: "M0 Foundation and tag test"
labels: needs-human, hardware
depends_on: none
---

## Goal

Confirm that phones read secure tags on a truck before the design depends on it.

## Context

- Spec: Proof of presence (`docs/SPEC.md`)
- Blocked by: nothing

## Scope

- Buy at least two types of on-metal NTAG 424 DNA tag, plus one ordinary tag for comparison.
- Mount them on painted steel, aluminum, plastic and near a wheel end, on at least one tractor and one trailer.
- Read each spot with two iPhones and two Android phones, including one in a rugged case and one tester wearing work gloves.
- Try reading each exterior tag from inside the cab.
- Leave the tags on through washing, road salt and freezing weather for four weeks, checking weekly.

## Out of scope

- Writing keys to tags, or app development; any free NFC reader app is enough.

## Acceptance criteria

- [ ] Results are in `docs/field-tests/tags.md`: tag model, price, mount, phone, read range, tries needed and photos.
- [ ] No exterior tag can be read from the cab.
- [ ] One tag and mounting method is recommended, or the design is sent back for a rethink.
