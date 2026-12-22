---
title: "PDF and CSV exports"
milestone: "M4 Oversight"
labels: server, web, compliance, agent-ready
depends_on: 28, 29, 35
---

## Goal

A fleet can hand over complete, readable records.

## Context

- Spec: DSH-5; § 390.32, § 396.11 (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#28}}, {{#29}}, {{#35}}

## Scope

- Create a PDF of one inspection with vehicle, defects, certifications, driver review, signatures, amendments and record hash.
- Add an export for a vehicle and date range as a combined PDF or CSV, made by a background job.
- State on each PDF which parts are company policy and which relate to a federal report.
- Produce PDFs in Go without a headless browser.

## Out of scope

- Any statement that the fleet or vehicle is compliant.

## Acceptance criteria

- [ ] Exporting one record twice gives the same content.
- [ ] Long notes, 30 defects and names with accents do not break the layout; include sample files.
- [ ] Download links expire and work only for the same org.
- [ ] CSV cells are safe to open in a spreadsheet.

## Verify

```sh
make check
make test-integration
```
