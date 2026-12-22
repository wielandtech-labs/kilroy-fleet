---
title: "Driver app shell and server enrollment"
milestone: "M0 Foundation and tag test"
labels: mobile, agent-ready
depends_on: 02, 05
---

## Goal

One app can connect to any fleet's own server.

## Context

- Spec: Architecture; INS-8 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#02}}, {{#05}}

## Scope

- Set up an Expo development build with navigation, translation file, generated client and secure token storage.
- On first launch, enter a server address or scan an enrollment QR code; confirm the org name from `/api/v1/meta`.
- Require HTTPS, with an exception only in development builds.
- Add sign-in, sign-out, a sync status indicator and a "please update" screen based on the minimum app version.

## Out of scope

- Inspections, local inspection storage, or NFC.

## Acceptance criteria

- [ ] The app builds for Android and iOS in CI without store credentials.
- [ ] A wrong address, a server that is not Kilroy and an expired certificate each give a different plain message.
- [ ] Signing out with unsent work warns the driver; tests cover the check through a stub.
- [ ] The app requests no location permission, checked by a test on the built config.

## Verify

```sh
make check
```
