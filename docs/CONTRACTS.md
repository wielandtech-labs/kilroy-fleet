# Shared contracts

Names and rules that more than one issue depends on. If an issue and this file disagree, this file wins. Change it only in a pull request that says why.

## Conventions

- IDs are UUIDv7. The driver app creates IDs for walkarounds, inspections, scans, answers, defects, photos, signatures, crash reports and for the phone itself. The dashboard creates those of its crash reports. The server creates all others, including those of defects that no inspection reported.
- Times are RFC 3339 in UTC. A calendar day is a `YYYY-MM-DD` string in the site's time zone.
- Every table except `orgs` has `org_id`. Every query filters on it.
- Errors are `application/problem+json` with a stable `code` field.
- Lists use cursor paging: `?limit=50&cursor=...`, returning `next_cursor`.
- API paths start with `/api/v1`.

## Enums

| Name | Values |
| --- | --- |
| `role` | `admin`, `manager`, `mechanic`, `driver` |
| `permission` (extra) | `certify_repairs` |
| `inspection_type` | `pre_trip`, `post_trip`, `pre_shift` |
| `rule_set` | `fmcsa_396`, `none` (M6 adds sets for off-road equipment) |
| `meter_unit` | `mi`, `km`, `h` |
| `answer_result` | `ok`, `defect`, `not_applicable` |
| `defect_severity` | `safety`, `minor` |
| `defect_status` | `open`, `in_progress`, `waiting_parts`, `resolved`, `closed` |
| `certification_kind` | `repaired`, `repair_unnecessary` |
| `scan_method` | `nfc_secure`, `nfc_plain`, `qr`, `none` |
| `scan_verdict` | `pending`, `strong`, `basic`, `unverified`, `rejected` |
| `expected_status` | `due`, `done`, `late`, `missed`, `excused` |
| `vehicle_status` | `ok`, `open_defects`, `do_not_operate` |
| `tag_status` | `unassigned`, `active`, `damaged`, `retired` |
| `alert_kind` | `safety_defect`, `hold`, `missed_inspection` |
| `event_type` | `defect.reported`, `defect.changed`, `certification.signed`, `inspection.submitted`, `inspection.amended`, `inspection.missed`, `hold.placed`, `hold.released` |
| `fmcsa_item` | `service_brakes`, `parking_brake`, `steering`, `lights_reflectors`, `tires`, `horn`, `wipers`, `mirrors`, `coupling_devices`, `wheels_rims`, `emergency_equipment` |

`fmcsa_item` holds the 11 items of § 396.11, in its order. `service_brakes` includes trailer brake connections.

## Sites

- A site is `active` or `retired`, and never deleted. Its schedule and holidays stay, and everything that names it still shows its name.
- An active vehicle is always at an active site. So a site with active vehicles cannot be retired, and no vehicle can be added at, moved to or reactivated at a retired one. A retired vehicle can stay at a retired site.
- Names are unique among active sites only, so a retired site can have the same name as another. CSV files name active sites.

## Towing

- A vehicle type says whether its vehicles can tow (`can_tow`) and whether they can be towed (`can_be_towed`). A type can be both, such as a dolly, or neither, such as a bus. The name of a type means nothing.
- The app offers trailers only if the first vehicle of a walkaround can tow, and adds only vehicles that can be towed.
- The server never refuses an inspection because of these settings, which can change while a phone has no signal.

## Inspection templates

- A template belongs to one vehicle type and one inspection type. It has at most one draft, and published versions numbered from 1.
- The server creates zone and component IDs. An ID belongs to the vehicle type, and keeps its meaning from one version to the next and across inspection types. A tag in the zone "Front" therefore serves both the pre-trip and the post-trip, if both use the same zone ID.
- Starter templates are in `server/internal/starters/files/`. Importing one never changes an existing draft or version. A zone with the same name as one in another template of the vehicle type gets its ID, and so does a component in such a zone, unless those templates use the ID for two different names.
- Every component allows the answers `ok` and `defect`. `not_applicable` is optional.
- Publishing under `fmcsa_396` checks `pre_trip` and `post_trip` templates against the 11 items. Each item needs a component, a reason why it does not apply, or an admin's explicit confirmation. Other inspection types are not checked.
- Publishing under `none` checks nothing and leaves every FMCSA item out of the version.
- A version keeps the rule set it was published under. Changing the vehicle type's rule set affects only later versions.

## Tag address

`{public_url}/t/{public_id}` with these query values on secure tags:

| Key | Meaning |
| --- | --- |
| `u` | Tag UID, 14 hex characters |
| `n` | Read counter, 6 hex characters, most significant byte first |
| `c` | Signed code (SDMMAC), 16 hex characters |

- `public_id` is 128 random bits in lower-case base32 without padding.
- The QR code holds the address without query values.
- The app ignores the host. It sends the full raw string to its own server.
- Opening the address in a browser shows a help page and records nothing.

## Tags in zones

- `tag_status` is `unassigned` until the tag gets a zone, and `active` while it is in one. A `damaged` tag is still in its zone but needs replacing. `retired` is final.
- An assignment puts one tag in one zone of one vehicle. A zone of a vehicle has at most one tag at a time, and a tag is in at most one zone.
- An assignment includes the moment it starts and excludes the moment it ends. At the exact moment of a replacement, only the new tag is in the zone, and the old one is retired.
- A tag can only go in a zone of the vehicle type's current templates. A zone needs a tag if one of these templates requires a scan there.
- A current template is the latest published version for an inspection type that the vehicle type still has.

## Tag repair tasks

- A driver reports a problem with a tag by giving `tag_missing` or `tag_unreadable` as the reason for not scanning. The last scan of the zone in an inspection decides, because the driver can correct the reason or scan the tag after all. So an inspection holds at most one report for each zone.
- A zone of a vehicle has at most one open task. The first report opens it, and later ones join it. The time of a report is the corrected scan time.
- Putting a tag in the zone closes the task at that moment. A manager or admin can also close it by hand, with a reason. Retiring the tag, or moving it away, does not close it.
- A phone can send a report long after it was made. The report then joins the task that was open at the time, even if that one is closed by now. If the zone got a tag after the report, without a task, the report opens none.
- Reports and tasks are about the tag. They never change the tag's status, a defect or the vehicle's status.
- The list leaves out tasks of retired vehicles, which cannot get a tag.
- The share of unverified zones covers inspections completed in the last 30 days. Each zone that needed a scan counts once for each inspection. It is unverified if its best scan is, or if it has none. A zone with a `pending` scan does not count. The numbers are for vehicles, never for drivers.

## Enrollment code

The QR code that connects a phone to a server holds only `public_url` from `/api/v1/meta`, as plain text, such as `https://kilroy.example.com`. It holds no secret and signs nobody in.

## Signing in

- A session began with a password, a work account or a PIN (`sessions.method`), and `sign_in_allowed` in the database says whether that is still enough. Every request asks it, so a changed role or setting counts at once.
- A **work account** is one at the org's OpenID Connect provider. Each org has at most one provider, and the server uses the one of its first org. The sign-in uses the authorization code flow with PKCE, a state, a nonce, and a cookie that ties the answer to the browser that asked.
- The first time, a work account is linked to the active user with the same email address, which the provider must call verified. After that only the provider's `sub` counts. Nobody is added automatically. An admin can unlink it.
- The app starts the sign-in in the browser and gets back a code through `kilroy-fleet://work-account`. Another app could read that address, so the code works once, for 2 minutes, and only with the verifier that the app kept.
- An admin can require a work account for some roles. Then one **emergency admin** must exist, an active admin whose password always works. Nobody can deactivate them or take their admin role before another one is chosen. If `driver` is one of the roles, PINs do not work either.
- A **PIN** works only on an enrolled phone. An admin enrolls a phone by signing in on it, and the phone keeps a secret that goes along with every PIN. The enrollment code above has no part in this. Removing a phone ends the sessions that began with a PIN there.
- A driver has a **driver code**, unique in the org, and a PIN of 6 to 10 digits. The admin gets a temporary PIN that works for 7 days, and the driver must choose their own when they first use it. So nobody else knows the PIN behind a signature. A new PIN ends the driver's sessions that began with the old one.
- A session that began with a PIN holds only the role `driver` and no permission, whatever else the user may do.
- Wrong PINs count for the driver code (5), the phone (15) and the address (50), each within 15 minutes.
- Without an answer from the server, the phone itself accepts a PIN that the server accepted there before, for `pin_offline_days` after that. The org chooses 0 to 30 days, and 7 is the default. After 5 wrong tries it needs the server. This relies on the phone's clock and keychain. When the server refuses a PIN or ends the session, the phone stops accepting it.
- The session of a driver with a PIN goes on when they sign out on the phone, so that the phone can send what they signed. Each record goes out in the session of the driver who signed it, never in that of whoever uses the phone.

## Secure tag verification (NTAG 424 DNA)

Plain UID and counter mirroring, with the MAC input offset equal to the MAC offset, so the MAC covers an empty message.

1. Derive the tag's file-read key: HKDF-SHA256, input = 32-byte master key, salt = `org_id` bytes, info = `"kilroy/tag/v1" || UID || key number`, output 16 bytes.
   - `org_id` is the 16 bytes of the UUID. `kilroy/tag/v1` is ASCII, with no terminator. The UID is its 7 bytes in the order of `u`. The key number, which is the tag's own number for the key, is one byte.
   - Master keys have a version number, from 1 to 255. The version only selects the master key, and is not part of the derivation.
   - Changing any of this means writing every tag again.
2. `SV2 = 3C C3 00 01 00 80 || UID (7 bytes) || counter (3 bytes, least significant byte first)`
3. `session key = AES-CMAC(file-read key, SV2)`
4. `full = AES-CMAC(session key, empty message)`
5. `code` = the bytes of `full` at zero-based positions 1, 3, 5, 7, 9, 11, 13, 15.
6. Compare in constant time.

Known answer, using an all-zero file-read key (skip step 1):

| UID | Counter, LSB first | `n` | Expected `c` |
| --- | --- | --- | --- |
| `04DE5F1EACC040` | `3D0000` | `00003D` | `94EED9EE65337086` |

Known answer for all steps, with master key `000102...1E1F` (32 bytes counting up from zero), `org_id` `01234567-89ab-7def-8123-456789abcdef`, and the UID and counter above:

| Key number | File-read key | Expected `c` |
| --- | --- | --- |
| 0 | `66D95DCEA1E90738D97A6E286D974346` | `00D6AFE05745980A` |
| 2 | `6F69685BE0D994EC1E5E4ECE01A42498` | `1F9A08844854AD62` |

Reference: NXP application note AN12196.

## Fleet on the phone

- `GET /api/v1/sync/reference` gives the app what it needs offline: sites (retired ones too), vehicle types, active vehicles with their pending defects, current template versions, and tags that are in a zone. Users do not belong to sites, so every phone gets the whole organization.
- For the app, the current template version is the latest one for each vehicle type and inspection type. The vehicle type says which inspection types it still uses.
- Database triggers give every change to one of these records a revision, in `sync_changes`. Changes to one org are committed in the order of their revisions. A new kind of record in this feed needs its own trigger, and existing records need a revision in the migration that adds it.
- A cursor holds the org's `sync_epoch` and the last revision that the phone has. The app never reads it. With a cursor that the server does not know, the phone gets everything again.
- After a restore from a backup, `orgs.sync_epoch` must get a new random value, as `kilroy restore` does. Otherwise phones miss changes, because the server hands out the same revisions again.
- The app gets all pages first and then saves them in one transaction. A record that the server removes stays on the phone, marked as removed, while an unsent inspection there needs it.
- A tag comes with the SHA-256 of its public ID, in lower-case hex, not the ID itself. The app hashes the ID that it scanned and looks for the result. A list of public IDs would be enough to print copies of every QR code.
- A tag key, a chip's UID or another secret is never part of this feed.
- The app has one database for each server address. Unsent work belongs to one user on one server.
- Backups of the phone leave out these databases and the photos that are not sent yet, so restoring one does not bring back unsent work.

## Submitted inspections

- An inspection is sent as one signed record, with the phone's time at sync beside it. The server puts the record in one form: times in UTC and cut to microseconds, and every list in the order of its IDs. It returns the record in this form, and `record_sha256` in the signature is the hash of exactly that.
- Two requests with one inspection ID are the same if their records have the same hash. The phone's time at sync differs between retries, so it does not count, and the server keeps the first one.
- The signer is the user in whose session the phone sends the record. On a shared phone, that can be another one than the driver who uses it now.
- A record is finished when every component of its template version has an answer, and every defect has a note, and a photo ID or a reason if the template asks for a photo. Missing scans and photos that have not arrived yet do not matter.
- A driver who cannot take a photo gives one of these reasons in `no_photo_reason` of the defect: `camera_broken`, `camera_blocked` if the app may not use the camera, or `other`. A defect with a photo cannot have a reason. The template does not matter for this: a reason is also accepted where no photo is needed. The history of the defect keeps the reason too.
- A field added later to the record is left out of the JSON when it is not set. Otherwise earlier hashes no longer match.
- The time an inspection was completed is the time of its signature, corrected as scan times are, but never later than when the server received it.
- The template version must be for a vehicle type that the vehicle has or once had, because the type can change while a phone is offline. A retired vehicle and an older version are fine.
- A walkaround has one driver, and one inspection for each vehicle.

## Phones and crash reports

- While the app is open and connected, and someone is signed in, the phone says with `PUT /api/v1/phones/{id}` which signed inspections and reviews the server does not have completely. It names those of every driver who used the phone. Each request replaces what the phone said before. It is sent when that changes, when the app opens, and every hour. An app that is too old to send its work does this too, so the meaning of these fields must stay the same.
- The phone makes its ID for each server address. The ID is gone with the app's data. So a phone that lost its data comes back as another one, and the first stays on the list with what it held.
- The database view `held_reports` decides what counts as held. A report that the server has by now, with all photos that the phone named, does not count.
- A report needs attention if the server refused it, or if it was signed more than 24 hours ago. The number on Today counts phones, for all sites, because a phone has no site.
- This list is no record. It says what a phone claimed at a certain time, and nothing in an inspection depends on it.
- The app saves a crash on the phone together with the server's address, and sends it to no other server. Both the app and the dashboard report an error once until they are opened again. The server takes 50 reports from one user in 24 hours.
- The server takes out of a crash report what looks like a password, token, PIN, key, tag address or email address, before it stores it. Code that makes an error must still not put a secret or a name into its text.
- A daily job deletes crash reports after 90 days, and phones that hold nothing and said nothing for 90 days. A phone that holds something stays until an admin takes it off, which the audit log keeps as `phone.forgotten` with what the phone held.

## Photos

- A photo is a JPEG of at most 10 MiB, with at most 2048 pixels on its longer side. The device that took it creates the ID, resizes it, and removes the metadata before it saves or sends the photo.
- The server removes metadata again. It keeps only the color profile and which side is up. The picture itself is not encoded again.
- The device sends the SHA-256 of the bytes. The server stores that hash, and the hash of what it kept. It checks the second one each time it reads the photo.
- Two uploads with one ID are the same if their bytes have the same hash. A photo never changes.
- Photos and records can arrive in any order. A record can name a photo that never arrives.
- A photo that no record names is deleted 7 days after it was last sent. Sending it again starts the 7 days anew, or brings it back. A device therefore keeps a photo until the server has the record too, and sends the photos again if the record goes out days after them.
- Everyone in the org can read a photo by its ID. IDs cannot be guessed, and are only in records.
- A new column that holds photo IDs must be added to `ListUnusedPhotos` in `server/queries/photos.sql`, and to `CountRemovable` and `remove_expired_records` if the retention job removes its records. Records that name photos are saved under the org's lock, so that a photo is not deleted at the same moment.

## Expected inspections

- A schedule belongs to a site or a vehicle. It has weekdays, and for each inspection type a local deadline and a grace period. A vehicle with its own schedule ignores the one of its site. An empty schedule expects nothing.
- A vehicle is only expected to have the inspection types that its vehicle type uses. A retired vehicle is expected to have none.
- Nothing is expected of a vehicle on a holiday of its site, even if the vehicle has its own schedule, or on a day for which it is marked as not used.
- There is at most one expected inspection for each vehicle, day and inspection type. The server keeps them for the 7 days after today. A daily job adds new days, and a change to a schedule, site or vehicle takes effect at once.
- Changes never touch today or earlier days, in the time zone of the row or in that of the vehicle's site now. This includes holidays and days not used: to let a vehicle off today, excuse the row.
- A row keeps the site and time zone that held when its day began. Use that time zone to decide which day an inspection belongs to.
- Only rows that are `due` follow later changes. A row for a day ahead with another status stays.
- Deadlines are clock times. If clocks show a time twice on a day, the second one counts. If they skip it, the deadline moves on by as much, so 02:30 becomes 03:30.
- The grace period is how long after the deadline the server waits before a row is `missed`.
- An inspection belongs to the row of its vehicle, inspection type and local day of completion. If there are several, the one completed first counts, in whatever order they arrive. The others are extra: they are kept, and are not an error. An inspection counts for one row only: if the days of two rows overlap after a change of time zone, for the earlier day.
- With an inspection, a row is `done` if it was completed by the deadline, and otherwise `late`, even after the grace period. Without one it is `due`, and `missed` from the end of the grace period. A `missed` row still changes when its inspection syncs later, and a `late` one when an inspection that was completed earlier does.
- A manager can excuse a row that is `due`, `late` or `missed`, with a reason. It stays `excused` until that is undone, even if an inspection arrives. It then gets the status that it would have had. A row for a day ahead follows the schedule again. An excuse given before the day started can only be undone before then, because later nobody knows whether the schedule still asked for the inspection.
- Each change of status is kept with its cause: `inspection`, `grace_ended`, `excused` or `excuse_undone`. If a row for a day ahead is deleted after an excuse was undone, only the audit log keeps the excuse.

## Verdict rules

Apply in order. The first match sets the verdict. Store every reason that applies.

| # | Condition | Verdict | Reason code |
| --- | --- | --- | --- |
| 1 | `method = none` | `unverified` | the driver's reason: `tag_missing`, `tag_unreadable`, `phone_no_nfc`, `other` |
| 2 | Tag unknown, or belongs to another org | `rejected` | `unknown_tag` |
| 3 | Tag was in another zone or on another vehicle at the scan time, or was in no zone and not retired | `rejected` | `wrong_zone` |
| 4 | Tag was retired at the scan time | `rejected` | `retired_tag` |
| 5 | Secure method, code invalid | `rejected` | `bad_code` |
| 6 | Secure method, (tag, counter) already used by a different scan ID | `rejected` | `replay` |
| 7 | Secure method, code valid | `strong` | none |
| 8 | Plain NFC or QR | `basic` | none |

Flags are added without changing the verdict:

- `counter_order`: for one tag, counter order disagrees with the order of corrected scan times. This is a review hint, because a phone's clock can be changed between a scan and the sync. The flag goes to the scan that was judged later. It does not say which of the two is wrong.
- `clock_skew`: the phone clock was off by more than 5 minutes at sync.
- `secure_tag_basic_scan`: a secure tag was scanned by QR or read without a code.

Counter gaps are normal and never flagged.

Corrected scan time = phone time + (server time at sync - phone time at sync), but never later than the server time at sync.

- A secure tag is one with a recorded UID, master key version and file-read key number. One chip is one tag of an org.
- A code is valid only if the UID in the address is the one recorded for the tag, because the code does not cover the public ID. A secure scan without complete tap values, or of a tag that is not secure, has an invalid code.
- Only a valid code uses a counter, and only a scan with a valid code can be a `replay` or have the flag `counter_order`. Otherwise an invented counter could spoil a genuine tap. A scan with a valid code uses its counter even if another rule rejects it.
- The first scan that is judged with a valid code uses the counter for good.
- An unknown tag gets no other reason, because nothing else can be checked.
- If the server lacks the master key of a tag, its secure scans stay `pending`. The driver cannot help it. `kilroy verdicts recompute` judges them once the key is there.

A scan has the verdict `pending` until it is judged. Each time it is judged, the verdict is added to the earlier ones, and the latest counts. A text that is not a tag address counts as an unknown tag. A required zone without any scan counts as `unverified`.

An inspection's verification level is the weakest verdict among its required zones, in this order: `rejected`, `unverified`, `basic`, `strong`. If a zone has several scans, the best one counts, so a second try can make up for a failed one. While any scan is `pending`, the level is `pending`. If the template version requires no scan, there is no level.

## Defects

- Each `defect` answer creates a defect in the same transaction as the inspection. Its severity is the component's default in the template version, and its ID is the one from the phone.
- If the driver says that a problem was already reported, the answer names that defect in `existing_defect_id`, and the report becomes a `still_present` event of it. This needs a pending defect of the same vehicle, and of the same component if the defect has one. If the component's default is `safety` and the defect is `minor`, it also needs a component, and a manager who lowered its severity. Otherwise the report becomes a new defect: a report is never lost or refused, even if the defect was resolved while the phone was offline.
- A defect is pending while it is `open`, `in_progress` or `waiting_parts`.
- The history is a list of events, numbered from 1, that is only added to. Status, severity and assignee are always what replaying the events gives.
- `revision` is the number of the latest event. Every change names the revision that the person saw, and is refused with `defect_changed` if there is a newer one. Reports from inspections are not changes in this sense, and are never refused.
- Lowering the severity from `safety` needs a manager or admin, and a reason. Mechanics can raise it.
- Severity and assignee change, and work is recorded, only while the defect is pending. Comments are always possible.

## Defect status changes

| From | To | Who |
| --- | --- | --- |
| `open` | `in_progress` | mechanic, manager, admin |
| `in_progress` | `waiting_parts`, `open` | mechanic, manager, admin |
| `waiting_parts` | `in_progress` | mechanic, manager, admin |
| `open`, `in_progress`, `waiting_parts` | `resolved` | anyone with `certify_repairs`, with a signed certification |
| `resolved` | `closed` | system, when the next driver signs the review |
| `resolved`, `closed` | `open` | mechanic, manager, admin, with a reason |

`vehicle_status` is always calculated: `do_not_operate` if a `safety` defect is `open`, `in_progress` or `waiting_parts`, or if a manager placed a hold; else `open_defects` if any defect is in one of those statuses; else `ok`.

## Review of the last report

- The last report of a vehicle is the inspection that was completed last, whatever its type. A driver sees it before a pre-trip, with its amendments, its defects as they are now and their repair certifications. They also see other certified defects that no driver has reviewed since, the open defects, and when the phone last got data.
- If the last report listed defects, the driver signs before the pre-trip starts. If it listed none, no signature is asked for, even if there are other certified defects. A post-trip and a pre-shift inspection need no review.
- The signed record names the report, its amendments, each defect with the revision that the phone showed, and when the phone last got data. That is the version of the report that the driver saw.
- A review is a record of its own. It is kept if the report is out of date or not on the server yet, and if the pre-trip is never finished.
- A signed review closes each defect in it that is `resolved`, if the driver saw the latest certification: the revision that the phone showed is not older than the event of that certification. A defect that was certified later stays `resolved` until the next review. Nothing else closes a defect, and the `closed` event names its review in `review_id`.
- The closing has no user as its actor, because the system does it. The audit entry `report.reviewed` names the driver.
- An inspection that was signed on a phone is the last report there until the fleet data has it. Its new defects then have no revision in the review.
- A review never fills in an answer. The driver answers every component.

## Vehicle status and holds

- The rule is in the database function `vehicle_status`. No table keeps the result, so it changes in the transaction of the event that caused it. Use the function wherever the server needs the status.
- A hold belongs to a vehicle, and has a reason. Managers and admins place and release it, and releasing needs a reason too. A vehicle has at most one hold at a time. The earlier ones are kept.
- Holds and defects are separate. Certifying a defect never releases a hold, and releasing a hold never changes a defect.
- A retired vehicle cannot get a hold. It keeps the one it has, which can still be released.
- The status never stops an inspection, and nobody is locked out of a vehicle.
- In the feed for phones, a vehicle holds its status, its hold, its pending defects, its last report and its certified defects that nobody has reviewed. A change to any of them is a change to the vehicle.
- The app adds the defects reported on that phone. They can only make the status worse. A report leaves the phone's own list with the first sync that starts after the server has accepted it. Whoever writes answers in the app must save, take back and mark these reports with `FleetDatabase`.
- For `do_not_operate`, the app covers the screen with the reasons and the age of its data until the driver confirms having read them. A new reason brings this back.

## Events, emails and webhooks

- An event is written with `events.Write` in the transaction of the change that it is about, together with the job that sends it. A change that is rolled back sends nothing. Never send anything from a request itself.
- `docs/WEBHOOKS.md` describes the content of events. Other systems depend on it, so only add to it.
- People choose their emails for each site: `safety_defect` for a new safety defect or one that was raised to it, `hold` for a hold that was placed, and `missed_inspection`. The last one is for managers and admins, the others also for mechanics. Drivers get none. Nobody gets any without choosing, and only admins can choose for someone else.
- One event sends at most one email to a person. The server notes that it is about to send before the mail server can accept the email. If it then stops or loses the answer, it does not try again, because the email may have arrived, and it logs this. A refused email is tried again.
- A webhook gets each event at least once, always with the same ID.
- Missed inspections of one site and deadline share one event. It waits until no vehicle has time left for that deadline, and leaves out what arrived by then. There is never a second one for the same site and deadline.
- Webhooks may only lead to public addresses over HTTPS, apart from the networks in `KILROY_WEBHOOK_ALLOWED_NETWORKS`. The address is checked with each connection, because a name can lead somewhere else later. Redirects are not followed.
- Events and the log of their deliveries are deleted after 30 days. They are not part of the inspection record.

## Exports

- Managers and admins export: the PDF of one inspection at once, and the inspections of a vehicle over up to 366 days as one PDF or CSV file, which a job makes. Asking for such a file is in the audit log. `server/internal/exports/testdata` has samples.
- An export shows what was recorded. It never says that a vehicle is safe or that anyone complied with a rule.
- The same records always give the same bytes. A PDF therefore has no export time, only the time of its latest entry. Names, unit numbers, plates and sites are shown as they were at the time of each entry, which the audit log knows, so anything that can be renamed must log its values from before the change.
- Each section of a PDF is marked "Federal report" or "Company policy". An inspection has federal sections only if it is a post-trip with the rule set `fmcsa_396` and at least one defect. Its zones, scans and answers are company policy all the same.
- The days of an export are those of the inspection log. Missed inspections, photos, and defects that no inspection in these days reported are not in it, and the file for a vehicle says so.
- A file can be downloaded for 24 hours, by the managers and admins of its org who are signed in. Its content is then deleted, and the record of it 30 days later.
- A CSV cell that a spreadsheet could run as a formula gets a `'` in front. Every CSV file uses the package `spreadsheet` for that.
- A new event, status, reason or flag needs a text in `server/internal/exports/en.json`.

## Backups

- A backup is one tar file: `kilroy-backup.json` first, then the photos, the master keys for tags if someone asked for them, the database, and `complete.json` with a hash of all of it. A change that older versions cannot read needs a higher `format`.
- The database and the list of photos come from one moment. A photo that the storage has lost does not stop a backup, but it is reported.
- A restore checks the whole file before it touches the database, which must be empty. It fills it in one transaction.
- What must not come back after a restore goes in `afterLoad` in `server/internal/backup/restore.go`: sessions and links that ended since, and emails that may have been sent since. A new table with such records must be added there.
- A restore pauses the removal of records, as "Retention" says.
- Making and restoring a backup are in the audit log of every org.

## Signatures

Store signer, UTC time, the exact statement shown, and the SHA-256 of the signed record serialized with RFC 8785 (JSON Canonicalization Scheme).

### Certifications

- A certification resolves one defect, in the same transaction. The database refuses a `resolved` event without its own certification.
- `repair_unnecessary` needs a reason. `repaired` has none; the work is in the history.
- The signed record is the certification, the defect's vehicle, component and time of report, and every event up to the revision that the signer saw. Later events are not part of it, so reopening does not break it.
- A field added later to a defect event or to a certification is left out of the JSON when it is not set. Otherwise earlier hashes no longer match.
- Each kind has its own statement with a version, starting at 1. The signer sends the version they saw, and is refused with `statement_changed` if it is not the latest. The certification keeps the text itself.
- The signer needs `certify_repairs`, which no role includes. It also lets them read defects, but not change them in another way. They must have entered their password on the same device in the last 5 minutes. Signing in counts, refreshing a token does not. Otherwise the answer is `confirmation_needed`. With a work account, the provider must say in `auth_time` that they signed in there in the last 5 minutes, and the answer is `work_account_confirmation_needed`. Whoever signs in with a PIN cannot certify.
- The hash shows a change to the record. It does not stop someone who can write to the database from replacing the hash too.

## Retention

- An org keeps everything, or keeps its records for a number of months in `orgs.keep_months`, from 4 to 600. Federal rules ask for three months, and the lowest whole number above that is 4.
- The database function `removable_records` is the only place that decides what can go. The preview and the daily job both ask it. It finds nothing for a period below three months. A new table that refers to an inspection, a defect or a review needs a line there or in `remove_expired_records`.
- The period starts on the day on which the driver completed the inspection, in the time zone of the inspection log. The record is kept through the same day of the month, some months later. If that month is too short, it is kept through the first day of the next one: November 30 and three months give March 1. It can go on the day after.
- A phone's clock can be wrong. Three months must therefore also have passed since the record arrived.
- An inspection stays while a defect that it reported is pending, or was certified or reported within the period, and while one of its tags has an open repair task on an active vehicle. It goes with its scans, verdicts, answers, signature and amendments.
- A defect, with its history and certifications, stays until every inspection that reported it is gone. An inspection can go before a defect that others reported after it. The history then still names it in `inspection_id`, because certifications sign the history.
- A review of the last report goes by its own day, once its report and the defects that it closed are gone. The entries for expected inspections go together with their inspections. Otherwise only the missed ones would be left.
- A legal hold covers a vehicle, a range of days, or a vehicle in a range of days, and can be open at either end. Admins place and release it, each with a reason. It keeps a defect if it covers any day from the report to the latest event. It is not a hold on the vehicle, and does not change `vehicle_status`.
- Keeping records for a shorter time than now needs the counts that the admin saw. If they are not exactly the present ones, nothing changes and the answer is `removal_not_confirmed`.
- The job removes the records of one vehicle in one transaction, under the org's lock, and writes an audit entry with the counts. A run that fails halfway is simply run again. The server's role can delete these records only through `remove_expired_records`, which takes no IDs of records.
- After a restore, the job removes nothing from an org until an admin confirms the setting and the legal holds, because changes to them after the backup are lost. `orgs.restored_backup_at` holds the time of the backup until then. After several restores without a confirmation it is the time of the first one's backup. The admin confirms the exact counts of what would go, as for a shorter time. `remove_expired_records` itself checks the pause, and the confirmation is in the audit log as `retention.confirmed`.
- Photos that only removed records named are released in the same transaction, if they were last sent more than 7 days ago. The daily job for photos finds the others. The content is deleted afterwards from the list in `removed_photos`, so a failed run leaves none behind.
- Audit entries are never removed, and neither are the counters of tags that were read. A read could otherwise be sent again.

## Audit log

- An entry is written with `audit.Write` in the transaction of the change that it is about. `AuditAction` and `AuditRecordKind` in `api/schemas/audit.yaml` list every action and every kind of record, and an entry with another one is refused, and the change with it.
- Only admins read it. The latest entry comes first, by the time of the action.
- An entry never holds a password, token, PIN, key or signature. `GET /api/v1/audit-log` returns the values as they were stored, so they must be left out when the entry is written.
- A new action needs a text in `audit.action` in `web/src/text/en.json`, and a new field in an entry one in `web/src/pages/audit/details.ts`. The page names a field that it does not know, but never shows its value.
- An entry has no site, so its days are those of the reader's time zone.

## Design limits

These are project decisions, listed in `docs/SPEC.md`. Do not build any of them, even as a helpful extra:

1. A picture or map of the vehicle that updates during an inspection.
2. A minimum time per zone, a duration limit shown to a driver, or an alert based on duration.
3. A report of time spent per zone or time between zones.
