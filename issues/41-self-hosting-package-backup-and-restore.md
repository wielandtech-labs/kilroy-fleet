---
title: "Self-hosting package, backup and restore"
milestone: "M5 Pilot release"
labels: infra, docs, agent-ready
depends_on: 21, 38
---

## Goal

One person can run Kilroy on a small server and recover from losing it.

## Context

- Spec: Architecture: Deployment (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#21}}, {{#38}}

## Scope

- Publish signed multi-architecture container images and a Compose file with Postgres and automatic HTTPS.
- Add `kilroy backup` and `kilroy restore`, covering the database and photos.
- Write guides for install, upgrade, backup, tag master key safekeeping and key rotation.
- Add Prometheus metrics for queues, sync errors and expected inspection jobs.

## Out of scope

- Helm chart or hosted service.

## Acceptance criteria

- [ ] CI installs from the guide's own commands, loads sample data, backs up, destroys the server, restores and compares.
- [ ] CI tests an upgrade from the previous release.
- [ ] The guide explains that losing the master key means tags must be written again, and that backups do not include it unless asked.
- [ ] Containers run as a non-root user.

## Verify

```sh
make check
```
