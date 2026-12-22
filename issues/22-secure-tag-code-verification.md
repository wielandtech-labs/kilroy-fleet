---
title: "Secure tag code verification"
milestone: "M2 Secure NFC"
labels: server, security, agent-ready
depends_on: 03
---

## Goal

The server can tell a genuine tag tap from an invented one.

## Context

- Spec: Contracts: Secure tag verification (`docs/SPEC.md`)
- Shared names and rules: `docs/CONTRACTS.md`
- Working rules and commands: `AGENTS.md`
- Blocked by: {{#03}}

## Scope

- Create `internal/tagcrypto` with key derivation, session key, code calculation and address parsing, exactly as in the contracts file.
- Use a maintained AES-CMAC library, or write CMAC with the RFC 4493 test vectors.
- Load the master key from a file or environment variable, support a key version number, and refuse all-zero keys outside tests.

## Out of scope

- Database access, HTTP handlers or verdicts. This package has no side effects.

## Acceptance criteria

- [ ] The known answer in the contracts file passes.
- [ ] Changing any one bit of UID, counter or code fails the check.
- [ ] Codes are compared in constant time.
- [ ] A fuzz test of the address parser runs in CI for 30 seconds without a panic.
- [ ] Keys never appear in errors, logs or formatted output.

## Verify

```sh
make check
make test-integration
```
