---
title: "Photo upload and storage"
milestone: "M1 Fleet setup and inspections"
labels: server, mobile, agent-ready
depends_on: 05
---

## Goal

Photos taken offline arrive intact and stay private.

## Context

- Spec: INS-4, INS-5 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#05}}

## Scope

- Add a storage interface with local disk and S3-compatible versions.
- Add upload by phone-created ID, with SHA-256, size and type checks.
- On the phone, resize to a sensible limit and remove location metadata before saving.
- Serve photos only to signed-in users of the same org, through short-lived links or the server.
- Remove uploads that no record refers to after 7 days.

## Out of scope

- Video, or image editing.

## Acceptance criteria

- [ ] An upload whose hash does not match is refused.
- [ ] A photo with GPS metadata has none after processing, proven with a fixture; the server strips it too.
- [ ] Files that only claim to be images are refused.
- [ ] Both storage versions pass the same test suite.

## Verify

```sh
make check
make test-integration
```
