# Kilroy Fleet specification

Last updated 2026-12-22.


## Summary

Kilroy Fleet ("Kilroy" for short) is a self-hosted, open source inspection system. Drivers tap an NFC tag at each zone of a truck or trailer, so a report cannot be filled in entirely from the cab.

It covers both pre-trip and post-trip inspections. V1 supports tractor-trailers, straight trucks, buses and concrete mixers; heavy equipment (“yellow iron”) is a stretch goal.

| Decision | Choice for v1 | Why |
| --- | --- | --- |
| Proof of presence | NTAG 424 DNA NFC tag in each zone, with a printed QR code as backup | A tap needs the phone within centimetres, and each tap carries a one-time code |
| Bluetooth pucks | Not in v1 | Signal strength cannot reliably tell the cab from the front bumper, and pucks need batteries |
| Driver app | One Expo (React Native) app for Android and iPhone | iPhone browsers cannot read NFC, and yards lose signal, so the app must work offline |
| Server | Go and Postgres, shipped as one container plus a database | Simple to self-host, and maintainable by a Go developer |
| Dashboard | React and TypeScript, served by the Go binary | One thing to deploy |
| License | AGPL-3.0 for server and dashboard, Apache-2.0 for the driver app | Keeps hosted forks open while avoiding AGPL friction with the App Store |
| Failed scans | Never block a report; mark the zone unverified | Stopping a driver from reporting a defect is worse than a missing scan |

A tap proves that a phone was at the tag. It does not prove that anyone looked at the brakes, and the product should never claim that it does.

## What FMCSA requires

Federal rules require a driver to be satisfied with the vehicle before driving, but they require a written report only after the day’s work, and only when there is a defect. A recorded pre-trip is therefore company policy, and the product must label it that way.

| Rule | What it says | What the product does |
| --- | --- | --- |
| [§ 392.7](https://www.law.cornell.edu/cfr/text/49/392.7) | The driver must be satisfied that 11 listed items work before driving | Starter templates cover all 11 |
| [§ 396.13](https://www.ecfr.gov/current/title-49/subtitle-B/chapter-III/subchapter-B/part-396/section-396.13) | Before driving, the driver reviews the last report if one was required, and signs if it listed defects | Pre-trip opens with the last defect report and its repair certification |
| [§ 396.11(a)(1)–(2)](https://www.ecfr.gov/current/title-49/subtitle-B/chapter-III/subchapter-B/part-396/section-396.11) | Written, signed report for each vehicle at the end of the day’s work; none needed if no defect was found | Separate post-trip type; one record per tractor and per trailer |
| § 396.11(a)(3) | Safety defects are repaired before the vehicle runs again, and the carrier certifies that the repair was made or was unnecessary | A signed certification is the only way to resolve a defect |
| § 396.11(a)(4) | Keep the report, repair certification and driver review for three months | Retention cannot be set below three months |
| § 396.11(a)(5) | A carrier operating only one commercial vehicle is exempt | Setup explains this; nothing is switched off automatically |
| [§ 390.32](https://www.law.cornell.edu/cfr/text/49/390.32) | Electronic records and signatures are allowed if they are accurate, retained and reproducible | Reports are locked on submit and export to PDF |

Electronic reports are now named directly in § 396.11(a)(6) and § 396.13(d).

**The 11 items:** service brakes and trailer brake connections, parking brake, steering, lights and reflectors, tires, horn, wipers, mirrors, coupling devices, wheels and rims, and emergency equipment.

**Off-road equipment follows other rules.** Mines and quarries fall under [30 CFR § 56.14100](https://www.ecfr.gov/current/title-30/chapter-I/subchapter-K/part-56/subpart-M/subject-group-ECFR5e83c450b82f367/section-56.14100), which has the operator inspect self-propelled equipment before using it on a shift. Construction sites fall under OSHA. The FMCSA coverage check is therefore a setting on the vehicle type, not a rule for every machine.

Intermodal chassis (§ 396.11(b)), school bus rules and state rules are outside v1. This section is a product reading of the rules, not legal advice.

## Proof of presence

Use secure NFC tags as the standard, and print a QR code on the same label for phones or tags that fail.

| Method | Can it be faked from the cab? | Power | Phones | Role |
| --- | --- | --- | --- | --- |
| QR code | Yes, with a photo of each code | None | Any camera | Backup; counts as basic proof |
| Plain NFC tag | With effort: contents can be copied to another tag | None | Any NFC phone | Supported; counts as basic proof |
| Secure NFC (NTAG 424 DNA) | Not by copying: each read carries a counter and a code signed with the tag’s key | None | [iPhone 7 or later, and NFC Android phones](https://www.wakdev.com/en/knowledge-base/nfc-chips/nxp-ntag424-dna.html) | Standard; counts as strong proof |
| Bluetooth puck | Often: it can be heard from inside the cab | Battery | Any | Not in v1 |

### How a scan is judged

1. The driver starts an inspection in the app and picks a zone.
2. The app reads the tag and saves the tag ID, the counter, the signed code and the phone’s time. This works offline.
3. The zone’s checklist opens.
4. When the phone syncs, the server checks the code and sets a verdict: strong, basic, unverified or rejected.

| Situation | Verdict |
| --- | --- |
| Valid code, counter not seen before | Strong |
| Same tag and counter already used by another scan | Rejected as a replay |
| Counter order disagrees with the order of scan times | Strong, flagged for review |
| Gap in the counter | No flag; phones often read a tag more than once |
| Tag belongs to another vehicle or zone | Rejected |
| Tag damaged or missing | Unverified, with a reason and a live photo; opens a tag repair task |

A lower counter is not proof of cheating. Two offline phones can sync in the opposite order to their scans.

### What this does not stop

- **Tags moved into the cab.** Use tamper-evident mounting, and have a manager spot-check tags.
- **Taps saved and sent later by a modified app.** Counter order exposes some cases, not all.
- **Tapping without looking.** Only training, spot checks and defect trends address this.

Tags on steel need an on-metal (ferrite-backed) version. Range, adhesive and wash survival must be tested on a real truck before anyone buys in bulk.

## Product spec

Four roles share one set of records. A person can hold more than one role.

| Role | Can do |
| --- | --- |
| Admin | Everything below, plus users, vehicle types, templates, tags and settings |
| Fleet manager | See all inspections, excuse missed ones, triage defects, take vehicles out of service |
| Mechanic | Work defects, record repairs, and certify them if given that permission |
| Driver | Inspect vehicles, report defects, review and sign the last report |

### Fleet setup (admin)

- **FLT-1** Create sites, each with a time zone, and vehicles with unit number, type, site, VIN or serial number, optional plate, and a meter in miles, kilometres or hours. Import and export as CSV.
- **FLT-2** Define vehicle types. Starter types: tractor, trailer, straight truck, bus and concrete mixer. Each type sets which inspections it uses (pre-trip, post-trip or pre-shift) and which rule set its templates are checked against.
- **FLT-3** For each type, define ordered zones, and the components to inspect in each zone.
- **FLT-4** For each component, set instructions, allowed answers (OK, defect, not applicable), whether a defect needs a photo, and whether it is safety-critical by default.
- **FLT-5** Publish templates as numbered versions. Published versions never change, and every inspection keeps the version it used.
- **FLT-6** For types under the FMCSA rule set, before publishing, list which of the 11 FMCSA items no component covers. The admin can mark an item as not applicable, such as a horn on a trailer.
- **FLT-7** Assign a tag to a vehicle and zone by scanning it in the app. Replacing a tag retires the old one and keeps its history.

| Starter type | Zones |
| --- | --- |
| Tractor | Cab, front, driver side, rear and coupling, passenger side |
| Trailer | Nose and connections, left side, rear, right side |
| Straight truck | Cab, front, driver side, rear, passenger side |
| Bus | Driver area, front, left side, rear, right side, passenger interior |
| Concrete mixer | Cab, front, driver side, rear, passenger side, drum and hopper, chutes, rear controls and water system |

**Stretch types:** excavator, wheel loader and dozer.

### Inspections (driver)

- **INS-1** Start by scanning any tag on the vehicle or searching for its unit number. Add trailers to the same walkaround; each vehicle still gets its own record.
- **INS-2** Before a pre-trip, show the last defect report and repair certification, and collect a signature when one is needed.
- **INS-3** Scan a zone to open its checklist. Zones can be done in any order.
- **INS-4** If a scan fails, continue with a reason and a photo taken in the app. The zone is marked unverified.
- **INS-5** Answer each component. A defect needs a note, plus a photo if the template asks for one. A driver who cannot take the photo gives a reason instead.
- **INS-6** Show defects already open on the vehicle, so the driver can confirm one is still there instead of reporting it twice.
- **INS-7** Sign and submit. The record locks; later corrections are added as amendments.
- **INS-8** Every step from INS-1 to INS-7 works without signal for vehicles already on the phone. Unsent work survives an app restart and is never sent twice.
- **INS-9** The app never tells the driver that a vehicle is safe. It shows open defects and out-of-service status, and the driver decides.

### Dashboard (fleet manager)

- **DSH-1** Today view: due, done, late and missed inspections, unverified zones, open safety defects, vehicles out of service, and phones whose signed work is stuck.
- **DSH-2** Inspection list with filters for site, vehicle, driver, date, type, result and verification level.
- **DSH-3** Inspection detail: answers, photos, scan verdicts with reasons, signatures and amendments.
- **DSH-4** Defect list by status, age, severity and vehicle, for both pending and fixed defects.
- **DSH-5** PDF for one inspection, and CSV or PDF export for a vehicle and date range.
- **DSH-6** Email alerts for new safety defects and missed inspections.

### Missing inspections

An inspection is missing only if the system knew to expect one.

- **MIS-1** Admins set a schedule per vehicle or site: days in service, inspection types, and a local deadline.
- **MIS-2** Each expected inspection is due, done, late, missed or excused.
- **MIS-3** A manager can mark a vehicle as not used on a day, or excuse an entry, with a reason that is logged.
- **MIS-4** Schedule changes affect future days only.

### Repairs (mechanic)

| Status | Meaning | Who moves it on |
| --- | --- | --- |
| Open | Reported and not started | Mechanic or manager |
| In progress | Someone is working on it | Mechanic |
| Waiting for parts | Work is paused | Mechanic |
| Resolved | Certified as repaired, or as not needing repair | Certifier signs |
| Closed | The next driver has reviewed it | Automatic after the review |

- **MNT-1** Queue sorted with safety-critical defects first, then oldest. It must work well on a phone or shop tablet.
- **MNT-2** Record work done, parts, labor hours, meter reading and photos.
- **MNT-3** Resolving requires a signed statement: repaired, or repair unnecessary with a reason.
- **MNT-4** A resolved or closed defect can be reopened, which keeps the earlier certification on record.
- **MNT-5** An uncertified safety-critical defect marks the vehicle “do not operate” everywhere. Only certification clears it.

Parts inventory, preventive maintenance, hours-of-service logs and GPS tracking are not planned. Webhooks let an existing maintenance system take over repairs.

## Architecture

One Go server owns every decision; the phone only collects evidence and sends it when it can.

```mermaid
flowchart LR
  tagctl["tagctl<br/>writes tag keys"] --> tag["Zone tag<br/>secure NFC + QR"]
  tag --> app["Driver app<br/>offline database and queue"]
  app --> server["Go server<br/>API, tag verification, jobs, exports"]
  web["Web dashboard<br/>admin, manager, mechanic"] --> server
  server --> pg[("Postgres")]
  server --> photos[("Photos: disk or S3")]
```

Zone tag · Secure NFC chip · QR code printed · on the same label\
Driver app · Android and iPhone · Local database and photos · Queue of unsent reports\
Go server · API and sign-in · Tag code verification · Expected inspections, alerts · PDF and CSV exports · Serves the dashboard\
tagctl · Writes tag keys with · a USB reader\
Web dashboard · Admin, manager and · mechanic views\
Postgres · Records and · job queue\
Photos · Disk or · S3 storage

| Part | Choice |
| --- | --- |
| Repository | One repo: `server/`, `web/`, `mobile/`, `api/`, `docs/`, `deploy/` |
| API | OpenAPI 3.0 file is the source of truth; Go and TypeScript code is generated from it |
| Server | Go, chi router, pgx and sqlc, goose migrations, River for background jobs in Postgres |
| Dashboard | React, TypeScript, Vite; built files embedded in the Go binary |
| Driver app | Expo development build, react-native-nfc-manager, expo-camera, SQLite |
| Sign-in | Email and password, plus OpenID Connect; drivers can use a unit code and PIN on an enrolled phone |
| Deployment | Docker Compose first, Helm chart later |

One published app works for every self-hoster: on first launch it asks for a server address or scans an enrollment code.

### Main records

| Record | Key points |
| --- | --- |
| Organization, site, user | Every row carries `org_id`, so a hosted version stays possible |
| Vehicle, vehicle type | A vehicle has one type and is retired rather than deleted |
| Template version | Zones and components; read-only once published |
| Tag, tag assignment | Assignment has start and end times; the highest counter seen is stored on the tag |
| Inspection, walkaround | One inspection per vehicle; a walkaround groups a tractor and its trailers |
| Zone scan | Raw tag data, method, phone time, server time, verdict and reasons |
| Answer, defect, defect event | Defect history is a list of events, never overwritten |
| Certification, signature | Who, when, exact statement shown, and a hash of the record signed |
| Schedule, expected inspection | One expected row per vehicle, type and day |
| Audit entry | Append-only log of administrative and compliance actions |

### Rules that must always hold

1. A submitted inspection never changes. Amendments are separate records.
2. Phone-generated IDs make every upload safe to retry.
3. Tag keys never leave the server and `tagctl`. Each tag’s key is derived from a master key and the tag ID.
4. A verdict is recalculated from stored raw data, so a rule change can be replayed.
5. A verification problem never prevents a driver from submitting.
6. Phone time and server time are both stored, along with the phone’s clock offset at sync.
7. No location tracking. The app does not request GPS permission.
8. Vehicle and zone come from the server’s tag assignment, never from the web address stored on the tag.

## Roadmap

See [ROADMAP.md](ROADMAP.md).

## Risks and open questions

### Design limits

V1 has these limits, which contributors must not cross without a project decision:

1. Zones appear as a list, not as a vehicle picture that updates during the inspection.
2. No minimum time per zone, no duration limits shown to drivers, and no alerts based on durations.
3. No reports of time per zone or time between zones. Scan times appear only on the individual record.

### Risks

| Risk | Response |
| --- | --- |
| Tags fall off or fail in washing and winter | M0 tag test; QR code on the same label; tag repair tasks |
| Drivers see it as surveillance | No GPS, clear wording, and reports are never blocked |
| Records are used in a lawsuit | Accurate, locked records; each fleet sets its own retention above three months |
| App store delays | Internal test builds from M1 onward |

### Questions to settle

- [ ] Which fleet could pilot it? There is none yet, and M5 cannot finish without one.
- [ ] Do drivers use their own phones or company phones?
- [ ] Which heavy equipment matters most after mixers: excavators, loaders or dozers?
- [ ] Should a mechanic certify a repair alone, or does a manager have to confirm it?
- [ ] Which days count as “in service” for a vehicle that has no fixed schedule?
