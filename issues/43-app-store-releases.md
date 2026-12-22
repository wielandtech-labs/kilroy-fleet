---
title: "App store releases"
milestone: "M5 Pilot release"
labels: needs-human, mobile
depends_on: 25, 29, 31
---

## Goal

Fleets can install the driver app from the normal stores.

## Context

- Spec: Other risks: app store delays (`docs/SPEC.md`)
- Blocked by: {{#25}}, {{#29}}, {{#31}}

## Scope

- Open Apple and Google developer accounts in the project's name.
- Set up signing and release builds, with secrets kept in the CI provider.
- Write store listings under the name Kilroy Fleet, a privacy policy and data safety answers that match what the app does.
- Provide a demo server and account for store reviewers, including a way to review without a physical tag.

## Out of scope

- Paid features or analytics.

## Acceptance criteria

- [ ] The app is available through TestFlight and a Google Play testing track.
- [ ] The listing says that a Kilroy server is needed.
- [ ] Store text and artwork do not use the phrase "Kilroy was here".
- [ ] No store text claims FMCSA approval or certification.
