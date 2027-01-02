# SPDX-License-Identifier: AGPL-3.0-or-later

# Everything here needs only Go, Node and Docker, and `make seed`, `make test-self-hosting` and the tests on
# an emulator also Python.
# Tools run at pinned versions.
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
SQLC := go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.32.0
OAPI_CODEGEN := go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0
GOVULNCHECK := go run golang.org/x/vuln/cmd/govulncheck@v1.11.0
GITLEAKS := go run github.com/zricethezav/gitleaks/v8@v8.30.1
# Downloads the lists of known flaws, so that it does not send anyone the list of what Kilroy uses.
OSV_SCANNER := go run github.com/google/osv-scanner/v2/cmd/osv-scanner@v2.8.1
OSV_FLAGS := --config osv-scanner.toml --offline-vulnerabilities --download-offline-databases

# Without cgo, no C compiler is needed.
export CGO_ENABLED := 0

API_DEPS := api/node_modules/.package-lock.json
WEB_DEPS := web/node_modules/.package-lock.json
MOBILE_DEPS := mobile/node_modules/.package-lock.json

ANDROID_APP := mobile/android/app/build/outputs/apk/release/app-release.apk
IOS_APP := mobile/ios/build/Build/Products/Release-iphonesimulator/KilroyFleet.app
FAKE_SCANNER_APP := mobile/android/app/build/outputs/fake-scanner/app.apk

.PHONY: generate generate-db generate-api check check-generated check-licenses check-alerts check-server check-web check-mobile fuzz test-integration test-browser test-self-hosting test-android test-walkaround build build-android build-android-fake-scanner build-ios image scan-secrets scan-dependencies scan-image dev seed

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
	$(MAKE) check-licenses check-alerts check-server check-web check-mobile

check-generated:
	cd server && go run ./tools/generatedcheck .. $(MAKE) generate

check-licenses:
	cd server && go run ./tools/licensecheck ..

# Uses the version of Prometheus that compose.yaml runs.
check-alerts:
	docker run --rm --user "$$(id -u)" --volume "$(CURDIR)/deploy:/deploy:ro" --workdir /deploy --entrypoint promtool \
		"$$(sed -n 's/^ *image: \(prom\/prometheus:.*\)/\1/p' deploy/compose.yaml)" test rules alerts_test.yaml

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

# Follows docs/SELF_HOSTING.md on this computer: installs, adds the sample fleet, backs up, destroys the
# server, restores and compares. Then upgrades from the previous release. Needs ports 80 and 443.
test-self-hosting:
	python3 scripts/test_self_hosting.py restore
	python3 scripts/test_self_hosting.py upgrade

# Tries the app from build-android against a real server. Needs a running emulator with Android 13 or
# older, whose image is not the one with the Play Store: the test adds a certificate to the system.
test-android:
	cd server && go build -trimpath -o bin/kilroy ./cmd/kilroy
	KILROY_TEST_RESULTS=test-results/android KILROY_SERVER_LOG=test-results/android/server.log KILROY_LOG_LEVEL=info \
		./scripts/with-server.sh python3 scripts/test_android.py $(ANDROID_APP)

# Inspects a tractor and its trailer without a connection, and compares what the server gets with what the
# driver did. Uses the app from build-android-fake-scanner, and otherwise needs what test-android needs.
test-walkaround:
	cd server && go build -trimpath -o bin/kilroy ./cmd/kilroy
	KILROY_TEST_RESULTS=test-results/walkaround KILROY_SERVER_LOG=test-results/walkaround/server.log KILROY_LOG_LEVEL=info \
		./scripts/with-server.sh python3 scripts/test_walkaround.py $(FAKE_SCANNER_APP)

# Builds server/bin/kilroy with the dashboard inside.
build: $(WEB_DEPS)
	cd web && npm run build
	cd server && go build -trimpath -o bin/kilroy ./cmd/kilroy

# Builds the container image for this computer.
image:
	docker build --file deploy/Dockerfile --tag kilroy .

# Looks for passwords and keys in every commit. If it finds a real one, change that password or key first:
# removing it from the history is not enough. .gitleaksignore lists what is no secret.
scan-secrets:
	$(GITLEAKS) git --no-banner --redact --verbose .

# Looks for libraries with known flaws. For Go it reports only those that the code can reach.
# osv-scanner.toml lists what is ignored, and why.
scan-dependencies:
	cd server && $(GOVULNCHECK) ./...
	$(OSV_SCANNER) scan source $(OSV_FLAGS) --lockfile api/package-lock.json --lockfile web/package-lock.json --lockfile mobile/package-lock.json

# Looks for known flaws in everything that the container image holds. The plugin that is off asks deps.dev
# which image this one is built on, which changes nothing in the result.
scan-image: image
	mkdir -p test-results
	docker save kilroy --output test-results/image.tar
	$(OSV_SCANNER) scan image $(OSV_FLAGS) --x-disable-plugins baseimage --archive test-results/image.tar

# Both build the driver app from app.json, in mobile/android or mobile/ios, which are not
# in Git. No store account or signing key is needed: the results are only for testing.
# Needs the Android SDK and Java 17.
build-android: $(MOBILE_DEPS)
	cd mobile && CI=1 npx expo prebuild --no-install --platform android
	cd mobile/android && ./gradlew --no-daemon :server-check:testDebugUnitTest :app:assembleRelease -PreactNativeArchitectures=arm64-v8a,x86_64
	./scripts/check-android-app.sh $(ANDROID_APP)

# Builds the app again, with a scanner that takes the text of a tag from the keyboard. Only test-walkaround
# uses it. Run build-android first. The app is moved, so that it is never where the release build belongs.
build-android-fake-scanner:
	cd mobile/android && EXPO_OVERRIDE_METRO_CONFIG="$(CURDIR)/mobile/fake-scanner/metro.config.js" \
		./gradlew --no-daemon --init-script ../fake-scanner/init.gradle :app:assembleRelease -PreactNativeArchitectures=arm64-v8a,x86_64
	mkdir -p $(dir $(FAKE_SCANNER_APP))
	mv $(ANDROID_APP) $(FAKE_SCANNER_APP)
	./scripts/check-android-app.sh $(FAKE_SCANNER_APP) present

# Needs a Mac with Xcode and CocoaPods.
build-ios: $(MOBILE_DEPS)
	cd mobile && CI=1 npx expo prebuild --no-install --platform ios
	cd mobile/modules/server-check/ios-tests && swiftc ../ios/ConnectionFailure.swift main.swift -o ../../../ios/server-check-test
	mobile/ios/server-check-test
	cd mobile/ios && pod install
	cd mobile/ios && xcodebuild -quiet -workspace KilroyFleet.xcworkspace -scheme KilroyFleet \
		-configuration Release -destination 'generic/platform=iOS Simulator' -derivedDataPath build \
		CODE_SIGNING_ALLOWED=NO ARCHS=$$(uname -m) build
	./scripts/check-ios-app.sh $(IOS_APP)
	./scripts/check-ios-backup.sh $(IOS_APP)

dev: $(WEB_DEPS)
	./scripts/dev.sh

# Adds a sample fleet to the server of `make dev`, which has to be running with an empty database.
seed:
	./scripts/seed.sh

%/node_modules/.package-lock.json: %/package.json %/package-lock.json
	cd $* && npm ci
	@touch $@
