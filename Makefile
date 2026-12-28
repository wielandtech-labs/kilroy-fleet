# SPDX-License-Identifier: AGPL-3.0-or-later

# Everything here needs only Go, Node and Docker. Tools run at pinned versions.
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
SQLC := go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.32.0
OAPI_CODEGEN := go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0

# Without cgo, no C compiler is needed.
export CGO_ENABLED := 0

API_DEPS := api/node_modules/.package-lock.json
WEB_DEPS := web/node_modules/.package-lock.json
MOBILE_DEPS := mobile/node_modules/.package-lock.json

.PHONY: generate generate-db generate-api check check-generated check-licenses check-server check-web check-mobile fuzz test-integration test-browser test-android build build-android build-ios dev

generate: generate-db generate-api

generate-db:
	rm -f server/internal/db/*.gen.go server/internal/db/db.go server/internal/db/models.go
	cd server && $(SQLC) generate

# The first step also rejects an API definition that breaks the project's rules.
generate-api: $(API_DEPS)
	cd server && go run ./tools/openapi ../api/openapi.yaml ../api/dist/openapi.json
	rm -f server/internal/api/*.gen.go web/src/api/*.gen.ts mobile/api/*.gen.ts
	cd api && $(OAPI_CODEGEN) -config oapi-codegen.yaml dist/openapi.json
	cd api && npm run generate

# Generation runs first because it can rewrite files that the other checks read.
check:
	$(MAKE) check-generated
	$(MAKE) check-licenses check-server check-web check-mobile

check-generated:
	cd server && go run ./tools/generatedcheck .. $(MAKE) generate

check-licenses:
	cd server && go run ./tools/licensecheck ..

# Some tests read api/ and docs/, and Go's test cache ignores files outside server/.
check-server:
	cd server && go mod tidy -diff
	cd server && $(GOLANGCI_LINT) run ./...
	@echo "Checking that the linter rejects time.Now"
	@cd server && $(GOLANGCI_LINT) run ./testdata/clocklint 2>&1 | grep -q "use the clock package"
	cd server && go test -count=1 ./...

check-web: $(WEB_DEPS)
	cd web && npm run lint && npm run build && npm test

check-mobile: $(MOBILE_DEPS)
	cd mobile && npm run lint && npm run typecheck && npm test

# Go fuzzes one test at a time, so a new fuzz test needs its own line.
fuzz:
	cd server && go test -run='^$$' -fuzz='^FuzzParseAddress$$' -fuzztime=30s ./internal/tagcrypto

test-integration:
	cd server && go test -tags=integration -count=1 ./...

# Needs Chromium: run `npx playwright install chromium` in web/ once.
test-browser: build
	./scripts/test-browser.sh

# Tries the app from build-android against a real server. Needs a running emulator with Android 13 or
# older, whose image is not the one with the Play Store: the test adds a certificate to the system.
test-android:
	cd server && go build -trimpath -o bin/kilroy ./cmd/kilroy
	./scripts/with-server.sh python3 scripts/test_android.py mobile/android/app/build/outputs/apk/release/app-release.apk

# Builds server/bin/kilroy with the dashboard inside.
build: $(WEB_DEPS)
	cd web && npm run build
	cd server && go build -trimpath -o bin/kilroy ./cmd/kilroy

# Both build the driver app from app.json, in mobile/android or mobile/ios, which are not
# in Git. No store account or signing key is needed: the results are only for testing.
# Needs the Android SDK and Java 17.
build-android: $(MOBILE_DEPS)
	cd mobile && CI=1 npx expo prebuild --no-install --platform android
	cd mobile/android && ./gradlew --no-daemon :server-check:testDebugUnitTest :app:assembleRelease -PreactNativeArchitectures=arm64-v8a,x86_64
	./scripts/check-android-app.sh mobile/android/app/build/outputs/apk/release/app-release.apk

# Needs a Mac with Xcode and CocoaPods.
build-ios: $(MOBILE_DEPS)
	cd mobile && CI=1 npx expo prebuild --no-install --platform ios
	cd mobile/modules/server-check/ios-tests && swiftc ../ios/ConnectionFailure.swift main.swift -o ../../../ios/server-check-test
	mobile/ios/server-check-test
	cd mobile/ios && pod install
	cd mobile/ios && xcodebuild -quiet -workspace KilroyFleet.xcworkspace -scheme KilroyFleet \
		-configuration Release -destination 'generic/platform=iOS Simulator' -derivedDataPath build \
		CODE_SIGNING_ALLOWED=NO ARCHS=arm64 build
	./scripts/check-ios-app.sh mobile/ios/build/Build/Products/Release-iphonesimulator/KilroyFleet.app

dev: $(WEB_DEPS)
	./scripts/dev.sh

%/node_modules/.package-lock.json: %/package.json %/package-lock.json
	cd $* && npm ci
	@touch $@
