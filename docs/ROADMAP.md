# Roadmap

Build the QR version first, because it exercises the whole workflow before hardware is bought. Secure NFC then replaces the scan step.

Numbers are the file numbers in `issues/`. GitHub numbers may differ. An issue can start once everything in its "Needs" column is merged.

## M0 Foundation and tag test

**Done when:** Phones read tags on painted steel.

| # | Issue | Needs |
| --- | --- | --- |
| 01 | [Repository scaffold, licenses and CI](../issues/01-repository-scaffold-licenses-and-ci.md) | Nothing |
| 02 | [API contract skeleton and code generation](../issues/02-api-contract-skeleton-and-code-generation.md) | 01 |
| 03 | [Server skeleton with Postgres and test harness](../issues/03-server-skeleton-with-postgres-and-test-harness.md) | 01, 02 |
| 04 | [Organizations, users, roles and audit log](../issues/04-organizations-users-roles-and-audit-log.md) | 03 |
| 05 | [Sign-in, sessions and permission checks](../issues/05-sign-in-sessions-and-permission-checks.md) | 04 |
| 06 | [Dashboard shell](../issues/06-dashboard-shell.md) | 02, 05 |
| 07 | [Driver app shell and server enrollment](../issues/07-driver-app-shell-and-server-enrollment.md) | 02, 05 |
| 08 | [Field test: NFC tags on a real truck](../issues/08-field-test-nfc-tags-on-a-real-truck.md) (person) | Nothing |

## M1 Fleet setup and inspections

**Done when:** An offline walkaround syncs once.

| # | Issue | Needs |
| --- | --- | --- |
| 09 | [Sites, vehicle types and vehicles](../issues/09-sites-vehicle-types-and-vehicles.md) | 05 |
| 10 | [Inspection templates with versions and FMCSA coverage check](../issues/10-inspection-templates-with-versions-and-fmcsa-coverage-check.md) | 09 |
| 11 | [Starter templates for four vehicle types](../issues/11-starter-templates-for-four-vehicle-types.md) | 10 |
| 12 | [Dashboard: sites, vehicles and users](../issues/12-dashboard-sites-vehicles-and-users.md) | 06, 09 |
| 13 | [Dashboard: template editor](../issues/13-dashboard-template-editor.md) | 06, 10, 11 |
| 14 | [Tags, assignments and printable QR labels](../issues/14-tags-assignments-and-printable-qr-labels.md) | 09, 10 |
| 15 | [Driver app: local database and fleet download](../issues/15-driver-app-local-database-and-fleet-download.md) | 07, 09, 10, 14 |
| 16 | [Submit inspections: safe to retry and locked](../issues/16-submit-inspections-safe-to-retry-and-locked.md) | 10, 14 |
| 17 | [Photo upload and storage](../issues/17-photo-upload-and-storage.md) | 05 |
| 18 | [Driver app: walkaround and checklists with QR](../issues/18-driver-app-walkaround-and-checklists-with-qr.md) | 15 |
| 19 | [Driver app: sign, submit and offline queue](../issues/19-driver-app-sign-submit-and-offline-queue.md) | 16, 17, 18 |
| 20 | [Driver app: assign and replace tags](../issues/20-driver-app-assign-and-replace-tags.md) | 14, 15 |
| 21 | [End-to-end test of an offline walkaround](../issues/21-end-to-end-test-of-an-offline-walkaround.md) | 12, 13, 19, 20 |

## M2 Secure NFC

**Done when:** Copied and replayed taps are caught.

| # | Issue | Needs |
| --- | --- | --- |
| 22 | [Secure tag code verification](../issues/22-secure-tag-code-verification.md) | 03 |
| 23 | [tagctl: write keys to NFC tags](../issues/23-tagctl-write-keys-to-nfc-tags.md) | 08, 14, 22 |
| 24 | [Scan verdicts](../issues/24-scan-verdicts.md) | 16, 22 |
| 25 | [Driver app: NFC scanning](../issues/25-driver-app-nfc-scanning.md) | 18, 24 |
| 26 | [Tag problems and repair tasks](../issues/26-tag-problems-and-repair-tasks.md) | 14, 24 |

## M3 Defects and repairs

**Done when:** A defect goes from report to closed.

| # | Issue | Needs |
| --- | --- | --- |
| 27 | [Defect records and status changes](../issues/27-defect-records-and-status-changes.md) | 16 |
| 28 | [Repair certification and signatures](../issues/28-repair-certification-and-signatures.md) | 27 |
| 29 | [Last report review before a pre-trip](../issues/29-last-report-review-before-a-pre-trip.md) | 19, 28 |
| 30 | [Mechanic queue and repair screens](../issues/30-mechanic-queue-and-repair-screens.md) | 06, 28 |
| 31 | [Vehicle status and manager holds](../issues/31-vehicle-status-and-manager-holds.md) | 27, 28 |

## M4 Oversight

**Done when:** A skipped inspection shows that day.

| # | Issue | Needs |
| --- | --- | --- |
| 32 | [Inspection schedules and expected inspections](../issues/32-inspection-schedules-and-expected-inspections.md) | 16 |
| 33 | [Match inspections and mark missed ones](../issues/33-match-inspections-and-mark-missed-ones.md) | 32 |
| 34 | [Dashboard: Today view](../issues/34-dashboard-today-view.md) | 06, 24, 31, 33 |
| 35 | [Dashboard: inspection list and detail](../issues/35-dashboard-inspection-list-and-detail.md) | 24, 33 |
| 36 | [Dashboard: defects](../issues/36-dashboard-defects.md) | 28, 31 |
| 37 | [PDF and CSV exports](../issues/37-pdf-and-csv-exports.md) | 28, 29, 35 |
| 38 | [Email alerts and webhooks](../issues/38-email-alerts-and-webhooks.md) | 31, 33 |

## M5 Pilot release

**Done when:** One fleet uses it for 30 days.

| # | Issue | Needs |
| --- | --- | --- |
| 39 | [Record retention](../issues/39-record-retention.md) | 28, 33, 37 |
| 40 | [OpenID Connect and driver PIN sign-in](../issues/40-openid-connect-and-driver-pin-sign-in.md) | 05, 07 |
| 41 | [Self-hosting package, backup and restore](../issues/41-self-hosting-package-backup-and-restore.md) | 21, 38 |
| 42 | [Threat model and security tests](../issues/42-threat-model-and-security-tests.md) | 26, 37, 38, 40, 41 |
| 43 | [App store releases](../issues/43-app-store-releases.md) (person) | 25, 29, 31 |
| 44 | [Legal review and 30-day pilot](../issues/44-legal-review-and-30-day-pilot.md) (person) | 08, 41, 42, 43 |

## M6 Heavy equipment (stretch)

**Done when:** A mixer and an excavator can each be inspected from start to finish.

| # | Issue | Needs |
| --- | --- | --- |
| 45 | [Concrete mixer starter templates](../issues/45-concrete-mixer-starter-templates.md) | 11, 18 |
| 46 | [Heavy equipment: tag test and rule review](../issues/46-heavy-equipment-tag-test-and-rule-review.md) (person) | 08 |
| 47 | [Heavy equipment types and pre-shift inspections](../issues/47-heavy-equipment-types-and-pre-shift-inspections.md) | 29, 33, 45, 46 |

## Later

Bluetooth or telematics signals as supporting evidence, trailer pool support, intermodal chassis reports, connectors for maintenance systems, random photo prompts, Spanish translation, a Helm chart and a hosted option.
