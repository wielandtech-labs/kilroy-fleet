# SPDX-License-Identifier: AGPL-3.0-or-later

# Everything here needs only Go, Node and Docker. Tools run at pinned versions.
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
SQLC := go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.32.0

# Without cgo, no C compiler is needed.
export CGO_ENABLED := 0

WEB_DEPS := web/node_modules/.package-lock.json
MOBILE_DEPS := mobile/node_modules/.package-lock.json

.PHONY: generate check check-generated check-licenses check-server check-web check-mobile test-integration dev

generate:
	rm -f server/internal/db/*.gen.go server/internal/db/db.go server/internal/db/models.go
	cd server && $(SQLC) generate

# Generation runs first because it can rewrite files that the other checks read.
check:
	$(MAKE) check-generated
	$(MAKE) check-licenses check-server check-web check-mobile

check-generated:
	cd server && go run ./tools/generatedcheck .. $(MAKE) generate

check-licenses:
	cd server && go run ./tools/licensecheck ..

check-server:
	cd server && go mod tidy -diff
	cd server && $(GOLANGCI_LINT) run ./...
	cd server && go test ./...

check-web: $(WEB_DEPS)
	cd web && npm run lint && npm run build && npm test

check-mobile: $(MOBILE_DEPS)
	cd mobile && npm run lint && npm run typecheck && npm test

test-integration:
	cd server && go test -tags=integration -count=1 ./...

dev: $(WEB_DEPS)
	./scripts/dev.sh

%/node_modules/.package-lock.json: %/package.json %/package-lock.json
	cd $* && npm ci
	@touch $@
