---
title: "API contract skeleton and code generation"
milestone: "M0 Foundation and tag test"
labels: api, agent-ready
depends_on: 01
---

## Goal

Every client and the server share one API definition.

## Context

- Spec: Architecture (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#01}}

## Scope

- Create `api/openapi.yaml` (OpenAPI 3.0.3), split into `api/paths/` and `api/schemas/` by area so parallel issues rarely touch the same file.
- Define shared schemas: every enum in the contracts file, problem errors, cursor paging and IDs.
- Define `GET /api/v1/meta`, returning server version, organization name and minimum app version.
- Generate Go server types and strict handlers with oapi-codegen, and TypeScript clients for `web/` and `mobile/`.

## Out of scope

- Endpoints owned by later issues.

## Acceptance criteria

- [ ] `make generate` twice in a row leaves no diff.
- [ ] A lint step rejects an operation with no `operationId`, security rule or error response.
- [ ] A test compares the enum values in the API file with those in `docs/CONTRACTS.md`.

## Verify

```sh
make check
```
