# API definition

`openapi.yaml` is the source of truth for the server and both clients. `make generate` rebuilds their code from it:

| Output | Used by |
| --- | --- |
| `server/internal/api/api.gen.go` | Server: types, chi routes and strict handlers |
| `web/src/api/client.gen.ts` | Dashboard |
| `mobile/api/client.gen.ts` | Driver app |

## Add an operation

1. Describe the path in `paths/<area>.yaml`, and the schemas only it uses in `schemas/<area>.yaml`.
2. Add one line for the path to `openapi.yaml`.
3. Run `make generate`, and commit the generated files.
4. Say who may use it in `rules`, in `server/internal/server/access.go`. A test fails until you do.

`make generate` stops if an operation:

- has no `operationId`
- has no `security` of its own (a public operation says `security: []`)
- has no error response, or has one that is not `application/problem+json`

Schema names must be unique across all files. The enums in `schemas/enums.yaml` must match `docs/CONTRACTS.md`.
