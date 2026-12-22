---
title: "Driver app: NFC scanning"
milestone: "M2 Secure NFC"
labels: mobile, agent-ready
depends_on: 18, 24
---

## Goal

Drivers tap a tag instead of aiming a camera.

## Context

- Spec: INS-3; Proof of presence (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#18}}, {{#24}}

## Scope

- Add NFC to the `ZoneScanner` interface with react-native-nfc-manager on Android and iOS.
- Save the full raw string from the tag, and detect whether it has a code.
- Offer QR when the phone has no NFC, NFC is off, or a tag fails twice.
- Give sound, vibration and on-screen confirmation, usable with gloves and in noise.
- Add NFC to the tag assignment mode from issue {{#20}}.

## Out of scope

- Verifying codes on the phone, which has no keys. Background scanning when the app is closed.

## Acceptance criteria

- [ ] Opening a tag's web address in the app, or pasting one, can never create a scan.
- [ ] One tap creates one scan, even if the phone reads the tag several times.
- [ ] Unit tests cover an empty tag, another company's tag, a canceled read and a tag removed too early.
- [ ] The pull request includes a checklist for a maintainer to run on a real iPhone and Android phone.

## Verify

```sh
make check
```
