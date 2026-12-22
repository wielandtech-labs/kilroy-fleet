---
title: "Tags, assignments and printable QR labels"
milestone: "M1 Fleet setup and inspections"
labels: server, web, agent-ready
depends_on: 09, 10
---

## Goal

Each vehicle zone can have a tag, and tag history is kept.

## Context

- Spec: FLT-7; Proof of presence (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#09}}, {{#10}}

## Scope

- Add tags with public IDs and `tag_status`, and assignments with start and end times.
- Add endpoints to create a batch, look up, assign, replace and retire a tag.
- Add a printable PDF of labels with QR code, unit number and zone name, at two common label sizes.
- Add the `/t/{public_id}` help page described in the contracts file.
- Add a dashboard screen that shows which zones on each vehicle have no active tag.

## Out of scope

- Writing to NFC chips. Judging scans.

## Acceptance criteria

- [ ] A zone on a vehicle has at most one active tag, enforced by the database.
- [ ] Looking up who held a zone at a past time returns the right tag, including at the exact moment of a change.
- [ ] The help page shows no vehicle, org or driver details.
- [ ] Printed codes scan with a phone at arm's length; include a photo in the pull request, or ask a maintainer to check.

## Verify

```sh
make check
make test-integration
```
