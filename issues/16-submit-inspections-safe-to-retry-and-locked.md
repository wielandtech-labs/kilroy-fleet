---
title: "Submit inspections: safe to retry and locked"
milestone: "M1 Fleet setup and inspections"
labels: server, compliance, agent-ready
depends_on: 10, 14
---

## Goal

Accept a finished inspection exactly once and never change it.

## Context

- Spec: INS-1, INS-5, INS-7; rules 1, 2, 5, 6 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#10}}, {{#14}}

## Scope

- Add tables for walkarounds, inspections, answers, zone scans, signatures and amendments.
- Add `PUT /api/v1/inspections/{id}`, taking the full record in one request with phone-created IDs.
- Store raw scan data with phone time, phone time at sync, and server time.
- Check answers against the template version named in the request, including older published versions.
- Add amendments as separate records, and read endpoints with filters.
- Set each scan's first verdict to `pending`; for M1 judge QR scans using contract rules 1 to 4 and 8.

## Out of scope

- Secure NFC checks, which are issue {{#24}}. Defect records, which are issue {{#27}}.

## Acceptance criteria

- [ ] Sending the same request ten times at once creates one inspection, and each call returns the same result.
- [ ] The same ID with different content returns 409.
- [ ] A failed or missing scan never causes a rejection of the inspection.
- [ ] Trying to update a submitted inspection as the application role fails.
- [ ] An unfinished inspection cannot be submitted; the error names the missing answers.

## Verify

```sh
make check
make test-integration
```
