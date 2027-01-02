# Threat model

How someone could cheat with Kilroy or break into it, what stops them, and what does not. It covers five kinds of people: drivers who cheat, certifiers and managers who are dishonest, whoever finds or steals a phone, outsiders, and other orgs on the same server.

Each threat has the same four lines:

- **Stops it:** what makes the attempt fail.
- **Reveals it:** what does not stop it, but leaves a trace that someone can find.
- **Not covered:** what still works. Each [accepted gap](#accepted-gaps) has a number.
- **Tests:** what proves the first two lines.

`make check` fails if a threat has neither a test nor an accepted gap, if a test in this file does not exist, or if no threat mentions a gap. It cannot tell whether a test proves enough. That needs a reader.

When you add a feature, add the ways to abuse it here. Report a security problem as [SECURITY.md](../SECURITY.md) says, not in this file.

## What has to hold

1. A record says what a phone sent and who signed it, and nobody can change it later without a trace.
2. A strong verdict means that a phone read this tag, and that nobody used this read before. It does not mean that anyone looked at the vehicle.
3. An org sees and changes only its own records.
4. A problem with a scan never stops a driver from reporting. So Kilroy reveals most cheating instead of blocking it.

`tagctl`, which writes keys to secure tags, is [not finished yet](https://github.com/wielandtech-labs/kilroy-fleet/issues/23). Until then every tag counts as plain, and no scan gets more than a basic verdict.

## Drivers who cheat

### D1. Scan photos of the QR codes from the cab

- **Stops it:** Nothing.
- **Reveals it:** The verdict is only `basic`. A secure tag that was scanned by its QR code also gets the flag `secure_tag_basic_scan`.
- **Not covered:** [G3](#g3-tapping-without-looking)
- **Tests:** `TestSecureScans`, `TestJudge`

### D2. Copy a tag, or send one tap twice

- **Stops it:** A secure tag signs each read with a counter, and the server accepts a counter once. A copy of a tag cannot make new codes. Removing old records does not free their counters.
- **Reveals it:** The scan is `rejected` with the reason `replay` or `bad_code`.
- **Not covered:** A copy of a plain tag or QR code gives a `basic` verdict, as the original does.
- **Tests:** `TestReplay`, `TestOneOfManyCopiesCounts`, `TestCounterIsUsedOnce`, `TestUsedReadsStayUsed`

### D3. Change or invent the text of a tap

- **Stops it:** The code covers the chip's UID and the counter, and the server compares the UID with the one recorded for the tag. An invented counter does not use up a genuine one.
- **Reveals it:** The scan is `rejected` with the reason `bad_code` or `unknown_tag`.
- **Not covered:** Nothing known, as long as the master key is secret. See [G9](#g9-whoever-controls-the-server).
- **Tests:** `TestSecureScans`, `TestVerifyFailsWhenAnyBitChanges`, `TestKnownAnswer`, `FuzzParseAddress`

### D4. Scan the tag of another zone or vehicle

- **Stops it:** The server decides where a tag belongs, and never the text on it. It uses the assignment at the time of the scan.
- **Reveals it:** The scan is `rejected` with the reason `wrong_zone` or `retired_tag`.
- **Not covered:** [G1](#g1-tags-moved-into-the-cab)
- **Tests:** `TestSecureScans`, `TestVerdictsUseTheCorrectedScanTime`, `TestJudge`

### D5. Move the tags into the cab

- **Stops it:** Nothing in the software.
- **Reveals it:** Only a look at the vehicle.
- **Not covered:** [G1](#g1-tags-moved-into-the-cab)
- **Tests:** None.

### D6. Save taps at the vehicle and send them on another day

- **Stops it:** The app reads a tag only during an inspection, and a web address that someone opens or pastes never counts as a scan.
- **Reveals it:** The flag `counter_order`, if an older tap is said to be later than a newer one.
- **Not covered:** [G2](#g2-saved-taps-and-invented-times-from-a-modified-app)
- **Tests:** `TestCounterOrder`, `mobile/src/walkaround/nfc.iphone.test.tsx` "when a driver pastes it"

### D7. Set the phone's clock wrong, to seem on time

- **Stops it:** The server corrects times by the difference between its clock and the phone's, and accepts none in the future.
- **Reveals it:** The flag `clock_skew` from 5 minutes on. Both the phone's time and the time of arrival are in the record.
- **Not covered:** [G2](#g2-saved-taps-and-invented-times-from-a-modified-app)
- **Tests:** `TestVerdictsUseTheCorrectedScanTime`, `TestCompletedAtIsNeverInTheFuture`, `TestCounterOrder`

### D8. Say that a tag cannot be scanned

- **Stops it:** Nothing, because a driver must always be able to report.
- **Reveals it:** The zone is `unverified`, with a reason. A missing or unreadable tag opens a repair task, and managers see how many zones of each vehicle are unverified.
- **Not covered:** [G4](#g4-photos-that-show-something-else), because the photo beside the reason proves little.
- **Tests:** `TestWhatCountsAsAReport`, `TestUnverifiedZones`, `TestVerificationLevel`

### D9. Tap every zone and answer OK without looking

- **Stops it:** Nothing.
- **Reveals it:** Nothing directly. Defects that keep turning up right after a clean report are a hint.
- **Not covered:** [G3](#g3-tapping-without-looking)
- **Tests:** None.

### D10. Change a report after signing it

- **Stops it:** The server's role in the database cannot change or delete a submitted record. The same ID with other content is refused. Corrections are amendments of their own.
- **Reveals it:** The hash of the signed record no longer matches, if someone changes it in the database.
- **Not covered:** [G9](#g9-whoever-controls-the-server)
- **Tests:** `TestSameIDWithOtherContent`, `TestSubmittedInspectionsAreLocked`, `TestHashShowsTampering`, `TestRecordHashCoversEverything`

### D11. Sign as another driver

- **Stops it:** The signer must be the user whose session sends the record. On a shared phone, each driver needs their own PIN, and their work goes out in their own session.
- **Reveals it:** Nothing more.
- **Not covered:** [G5](#g5-people-who-share-a-sign-in)
- **Tests:** `TestRefusedInspections`, `TestRefusedReviews`, `TestDriversShareAPhone`, `mobile/src/sending/queue.test.ts` "stays through signing out, and is never sent as another driver"

### D12. Skip an inspection

- **Stops it:** Nothing.
- **Reveals it:** The expected inspection becomes `missed`, if the vehicle has a schedule. Managers can get an email.
- **Not covered:** A vehicle without a schedule. The server cannot know that it was used.
- **Tests:** `TestStatusFollowsTheClock`, `TestMissedInspectionsShareOneMessage`

### D13. Hide a new defect behind an old one

- **Stops it:** A report joins an earlier defect only if that is pending, on the same vehicle and component, and not less severe without a manager's decision. Otherwise it becomes a new defect.
- **Reveals it:** The defect's history has every report.
- **Not covered:** A driver who does not report the defect at all. See [G3](#g3-tapping-without-looking).
- **Tests:** `TestAlreadyReported`, `TestAlreadyReportedElsewhere`

### D14. Read other drivers' reports, or do the work of other roles

- **Stops it:** Each operation has a rule for who may use it, and one without a rule is closed. Drivers read only the inspections that they signed. Someone who signs in with a PIN is only a driver, whatever else they may do.
- **Reveals it:** Nothing more.
- **Not covered:** The app keeps the whole fleet on each phone, so every driver can see all vehicles, their open defects and their last reports. Every user can open a photo if they know its ID.
- **Tests:** `TestEveryRoleCrossing`, `TestOperationsHaveAccessRules`, `TestOperationWithoutRuleIsClosed`, `TestInspectionAccess`, `TestPINSessionIsOnlyADriver`

### D15. Say that the camera does not work, to report a defect without its photo

- **Stops it:** Nothing, because a driver must always be able to report. Without a photo and without a reason, the server refuses the inspection.
- **Reveals it:** The signed record, the inspection and the defect say that there is no photo, and which reason the driver gave.
- **Not covered:** [G4](#g4-photos-that-show-something-else), because a photo proves little either. Nothing counts how often a driver gives a reason.
- **Tests:** `TestReasonReplacesPhoto`, `TestCheckAgainstTemplate`

### D16. Get rid of a signed report before it is sent

- **Stops it:** Nothing. Someone can delete the app, or break the phone.
- **Reveals it:** The phone said which signed reports it holds. It stays on the page "Phones" with them, and on Today after 24 hours. Only an admin can take it off, and the audit log keeps what it held.
- **Not covered:** A phone that had no connection after the signature, or a modified app, says nothing. Then only the missed inspection shows, as in [D12](#d12-skip-an-inspection).
- **Tests:** `TestPhonesSayWhatTheyHold`, `TestForgetPhone`, `TestOldDeviceReportsAreRemoved`

## Certifiers and managers who are dishonest

### C1. Certify a repair that was not made

- **Stops it:** Nothing.
- **Reveals it:** The certification names the signer and the exact statement. The next driver sees it before the pre-trip, and signs if the last report listed defects. A mechanic or manager can reopen the defect, and the certification stays on record.
- **Not covered:** [G6](#g6-a-false-certification)
- **Tests:** `TestCertify`, `TestReopeningKeepsCertifications`, `TestLastReport`

### C2. Certify without permission, or on a device that someone left signed in

- **Stops it:** Certifying needs a permission that no role includes, not even admin, and a password or work account sign-in in the last 5 minutes. A PIN is not enough.
- **Reveals it:** Granting the permission is in the audit log.
- **Not covered:** [G7](#g7-nobody-has-to-read-the-audit-log), [G8](#g8-an-admin-who-acts-as-someone-else)
- **Tests:** `TestCertificationAccess`, `TestCertifyingNeedsARecentPassword`, `TestCertifyingWithAWorkAccount`, `TestUserChangesAreAudited`

### C3. Clear "do not operate" without a certification

- **Stops it:** The database refuses to resolve a defect without a certification. Mechanics cannot lower the severity.
- **Reveals it:** A manager can lower the severity or release a hold, but must give a reason, which stays in the history and the audit log.
- **Not covered:** Nothing stops a manager who gives a false reason.
- **Tests:** `TestOnlyCertificationsResolve`, `TestSeverity`, `TestHoldHistory`, `TestStatusChangesMatchTheContracts`

### C4. Change or delete a certification or a defect's history

- **Stops it:** The server's role in the database can only add to them.
- **Reveals it:** The check of a certification fails if the record or anything it covers was changed.
- **Not covered:** [G9](#g9-whoever-controls-the-server)
- **Tests:** `TestCertificationsAreLocked`, `TestDefectHistoryIsLocked`, `TestCheckShowsTampering`

### C5. Make missed inspections look fine

- **Stops it:** A change to a schedule never touches today or earlier days.
- **Reveals it:** An excuse needs a reason, and stays in the row's history and the audit log.
- **Not covered:** Nothing stops a manager who gives a false reason, or an admin who removes a schedule for the days ahead.
- **Tests:** `TestStartedDaysStayAsTheyWere`, `TestExcuse`, `TestStatusHistoryIsLocked`, `TestScheduleChangesAreAudited`

### C6. Remove old records that look bad

- **Stops it:** Nobody can remove a chosen record. An admin can shorten the retention period, but not below 4 months, and only after confirming the exact counts. A legal hold keeps records.
- **Reveals it:** The audit log has the change, and each removal with its counts. It is never deleted.
- **Not covered:** [G7](#g7-nobody-has-to-read-the-audit-log)
- **Tests:** `TestShorterRetentionNeedsConfirmation`, `TestServerCannotDeleteOtherRecords`, `TestLegalHolds`, `TestRetentionIsForAdmins`, `TestEntriesCannotBeChanged`

### C7. Sign as a driver or mechanic, as an admin

- **Stops it:** An admin never sees a PIN or password that someone chose.
- **Reveals it:** An admin can issue a temporary PIN or a reset link and use it. The audit log then names the admin, and the old PIN or password stops working, which its owner notices.
- **Not covered:** [G7](#g7-nobody-has-to-read-the-audit-log), [G8](#g8-an-admin-who-acts-as-someone-else)
- **Tests:** `TestAdminWhoTakesOverAPIN`, `TestTemporaryPIN`, `TestResetLink`

## Whoever finds or steals a phone

### P1. Use the app on an unlocked phone

- **Stops it:** An admin can sign the phone out or deactivate the user, which counts from the next request. Nobody can certify with a session older than 5 minutes without the password.
- **Reveals it:** The list of a user's devices.
- **Not covered:** [G10](#g10-an-unlocked-phone-until-someone-signs-it-out)
- **Tests:** `TestDeactivatingEndsSessions`, `TestDevices`, `TestCertifyingNeedsARecentPassword`

### P2. Guess a PIN on a shared phone

- **Stops it:** 5 wrong PINs lock a driver code, and 15 lock the phone, for 15 minutes each. Simple PINs are refused. A PIN works only on phones that an admin set up. Without a connection, the phone accepts only a PIN that worked there before, and 5 wrong ones end that.
- **Reveals it:** Nothing. The server does not record wrong PINs.
- **Not covered:** Someone who watches a driver type the PIN.
- **Tests:** `TestPINLimits`, `TestPINNeedsEnrolledPhone`, `TestCheckNewPIN`, `mobile/src/pins.test.tsx` "without a connection, only who was here before can sign in", `mobile/src/session/pin.test.ts` "five wrong tries need a connection, also if the app is closed in between"

### P3. Copy the tokens from a phone

- **Stops it:** They are in the phone's secure store, and not in backups. An access token works for an hour. A refresh token works once, and using an old one ends the session for both sides.
- **Reveals it:** The driver has to sign in again.
- **Not covered:** A phone whose system someone has broken into.
- **Tests:** `mobile/src/session/session.test.ts` "keeps everything in the secure store, out of backups", `TestRefreshTokensRotate`, `TestSimultaneousRefreshHasOneWinner`, `TestRefreshTokenExpires`

### P4. Read the data on the phone

- **Stops it:** The fleet data has no keys, chip UIDs, public IDs of tags or passwords.
- **Reveals it:** Nothing.
- **Not covered:** [G11](#g11-fleet-data-in-the-phones-storage)
- **Tests:** `TestSyncReferenceHoldsNoSecrets`, `TestSyncOfSecureTagHoldsNoKey`

## Outsiders

### O1. Guess passwords

- **Stops it:** 10 wrong passwords lock an account, and 50 lock an address, for 15 minutes each. A password has at least 12 characters.
- **Reveals it:** Nothing. The answers do not say whether an account exists.
- **Not covered:** A restart of the server forgets the counts. Locking an account also locks its owner out for as long.
- **Tests:** `TestSignInLimits`, `TestSignInLimitBehindProxy`, `TestWrongCredentials`

### O2. Use the API without signing in

- **Stops it:** Every operation needs a session unless it is marked as public. The server reads no body before it knows who sent it.
- **Reveals it:** Nothing more.
- **Not covered:** Nothing known.
- **Tests:** `TestOperationsHaveAccessRules`, `TestEndlessBodies`

### O3. Steal a session in the browser

- **Stops it:** Scripts cannot read the cookie, and other sites cannot use it. Browsers run only the dashboard's own scripts, and no site can show a page of Kilroy in a frame. Changing the password ends the other sessions.
- **Reveals it:** The list of a user's devices.
- **Not covered:** Nothing known.
- **Tests:** `TestDashboardSession`, `TestSecurityHeaders`, `TestOtherSitesAreRefused`, `TestChangePassword`

### O4. Abuse the sign-in with a work account

- **Stops it:** The server checks the issuer, audience, signature, nonce and expiry. The answer works only in the browser that asked, once, and never leads to another site. The provider must have verified the email address.
- **Reveals it:** Linking an account is in the audit log.
- **Not covered:** Whoever controls the provider can sign in as anyone who uses it.
- **Tests:** `TestWrongProviderAnswers`, `TestSignInBelongsToOneBrowser`, `TestSignInNeverLeadsToAnotherSite`, `TestAppSignsInWithWorkAccount`

### O5. Overload the server with large files

- **Stops it:** A request can have 1 MiB, and a photo 10 MiB. The server reads no more than that. It looks at a photo's size in pixels before it decodes the picture. It takes 50 crash reports a day from one user, and cuts long ones.
- **Reveals it:** The log and the metrics.
- **Not covered:** [G13](#g13-floods-of-requests)
- **Tests:** `TestEndlessBodies`, `TestLargeBodyIsRefused`, `TestUploadRefusals`, `TestCleanLimitsTheSides`, `TestCrashReportsAreLimited`

### O6. Upload something harmful as a photo or a CSV file

- **Stops it:** Only a complete JPEG is stored, and its metadata is removed. A CSV cell that a spreadsheet could run as a formula gets a `'` in front.
- **Reveals it:** Nothing more.
- **Not covered:** A valid JPEG that uses a flaw in a browser or phone that shows it.
- **Tests:** `TestCleanRefusesWhatIsNoPhoto`, `TestCleanRemovesTheLocation`, `FuzzClean`, `TestCSVIsSafe`, `TestFormulasAreNeutralized`

### O7. Reach the internal network through the server

- **Stops it:** Webhooks and the sign-in provider may only be at public addresses, unless the settings allow a network. The server checks the address with each connection, and does not follow redirects of webhooks.
- **Reveals it:** The log of deliveries.
- **Not covered:** Only an admin can set either address.
- **Tests:** `TestPublicAddresses`, `TestClientChecksWhereItConnects`, `TestWebhookAddresses`, `TestProviderInPrivateNetwork`

### O8. Learn something from a tag

- **Stops it:** Every tag's address shows the same page, which records nothing and does not say whether the tag exists.
- **Reveals it:** Nothing.
- **Not covered:** The address names the server.
- **Tests:** `TestTagHelpPage`, `TestPageIsCompleteAndLoadsNothing`

### O9. Read secrets in the database, the logs or an answer

- **Stops it:** Passwords and PINs are stored as Argon2id hashes, and tokens as hashes. Master keys are only in the settings, and nothing prints them. An error can quote what someone typed or scanned, so the server takes what looks like a secret out of a crash report before it stores it. Only admins read crash reports.
- **Reveals it:** Nothing.
- **Not covered:** The secrets of webhooks and of the sign-in provider are in the database as they are, because the server needs them. See [G14](#g14-a-stolen-backup). A secret in an unusual form, or a person's name, can stay in a crash report.
- **Tests:** `TestSecretsStayOutOfDatabaseAuditAndLogs`, `TestPasswordHashes`, `TestKeysAreNeverShown`, `TestCrashReportsHoldNoSecrets`

### O10. Listen to the connection, or pretend to be the server

- **Stops it:** The app accepts only HTTPS, and never sends the tokens of one server to another. The dashboard's cookie works only over HTTPS. A webhook is signed, so that its receiver can check it.
- **Reveals it:** Nothing.
- **Not covered:** [G15](#g15-an-enrollment-code-for-another-server)
- **Tests:** `mobile/src/server/server.test.ts` "allows http only in development builds", `mobile/src/session/session.test.ts` "tokens never go to a server that replaced the current one", `TestPublicURL`, `TestSignatureIsStandard`

### O11. Use a flaw in a library, or a secret in the code

- **Stops it:** CI looks for secrets in the whole history with each change. It looks for known flaws in the libraries and the container image every day, and with each change to them.
- **Reveals it:** The daily run fails when a new flaw becomes known.
- **Not covered:** [G16](#g16-flaws-that-nobody-reported-yet)
- **Tests:** None. The scans are not tests.

## Other orgs on the same server

### T1. Use the ID of another org's record

- **Stops it:** Every query names the org of whoever asks. The answer is the same as for an ID that does not exist, so it gives nothing away.
- **Reveals it:** Nothing more.
- **Not covered:** Nothing known. The test finds the operations and their IDs in the API definition, so a new one is tested too, or the test fails.
- **Tests:** `TestEveryIDOfAnotherOrg`

### T2. Find another org's records in lists, counts, exports or the sync

- **Stops it:** The same rule. A filter with another org's ID finds nothing.
- **Reveals it:** Nothing more.
- **Not covered:** [G17](#g17-what-orgs-on-one-server-share)
- **Tests:** `TestEveryIDOfAnotherOrg`, `TestSyncOfAnotherOrg`, `TestFleetOfAnotherOrg`, `TestInspectionsOfAnotherOrg`, `TestRetentionStaysInTheOrg`

### T3. Use another org's tags, taps or phones

- **Stops it:** An org's ID is part of each tag's key. A tag of another org is unknown, and so is a phone that another org set up.
- **Reveals it:** The scan is `rejected`.
- **Not covered:** Nothing known.
- **Tests:** `TestSecureTagOfAnotherOrg`, `TestDerivedKeyDependsOnEveryInput`, `TestPhoneOfAnotherOrg`

## Accepted gaps

These work today, and the project knows it. A gap with an issue is meant to be closed.

### G1. Tags moved into the cab

A driver can take the tags off the vehicle, or have them stuck where they are easy to reach, and tap them all from the seat. The verdicts are strong. Use mounting that shows tampering, and have a manager look at the tags from time to time.

### G2. Saved taps and invented times from a modified app

A modified app can read each tag several times, keep the taps, and send them on other days with invented times. The server cannot know when a tap was made. The order of the counters exposes some cases, not all: taps that are sent in the order in which they were read look genuine. The time at which the server got the record is always real, so a report that arrives late is a hint. A helper at the vehicle can also send taps to a phone somewhere else.

### G3. Tapping without looking

A tap proves that a phone was at the tag. It does not prove that anyone looked at the brakes, and Kilroy never says so. Training, spot checks and a look at the defects that turn up later are what helps. A minimum time per zone, and reports about time per zone, are ruled out by the [design limits](CONTRACTS.md#design-limits).

### G4. Photos that show something else

The app takes photos with the camera and does not offer older ones. But a driver can take a picture of a picture, or of another vehicle, and a modified app can send any JPEG. Nobody checks what a photo shows until a person looks at it. Kilroy does not record where a photo was taken, on purpose.

### G5. People who share a sign-in

A driver can give someone else their password, PIN or unlocked phone. The record then has the wrong name, and nothing shows it.

### G6. A false certification

Someone with the permission can sign for a repair that nobody made. A signature makes them responsible, and does not make the statement true. Whether a second person has to confirm a repair is an open question in the [specification](SPEC.md#questions-to-settle).

### G7. Nobody has to read the audit log

Several threats above are only revealed by the audit log. Admins can search it on the page "Audit log", but Kilroy tells nobody about an unusual entry. Managers cannot open it. So if the only admin is the one who cheats, nobody else sees it, apart from people with access to the database.

### G8. An admin who acts as someone else

Admins can give anyone permission to certify, themselves too. They can also take over an account with a temporary PIN or a reset link, and sign as that person. Have few admins, and tell people to speak up when their PIN stops working.

### G9. Whoever controls the server

Someone with the database owner's password can change a record and its hash together, and delete audit entries. Someone with the master key can make genuine taps for every tag. Someone who can restore a backup can bring back an older state. Keep the server, its `.env` and the master key to as few people as possible. An export that someone else keeps shows later whether the records were changed.

### G10. An unlocked phone, until someone signs it out

The app asks for no password when it opens, because drivers have to work without a connection. Whoever has the unlocked phone can send reports as its driver until an admin signs the phone out. A session ends by itself after 90 days without use. Require a screen lock on phones, or use PINs on shared ones.

### G11. Fleet data in the phone's storage

The phone's database is not encrypted by the app. It relies on the phone's own encryption, which protects it while the phone is locked. The app tells iPhones to leave the database and the photos out of backups, and turns backups off on Android.

### G13. Floods of requests

Only sign-ins are limited. Someone who sends very many requests, or many very slow ones, can make the server unavailable. Signed reports wait on the phones meanwhile, and nothing is lost. If this happens, limit requests in the proxy.

### G14. A stolen backup

Backups are not encrypted. They hold all records and photos, the hashes of passwords and PINs, and the secrets of webhooks and of the sign-in provider. A PIN is short, so its hash can be broken by trying them all. The master key is not included unless someone asks for it. Encrypt backups before they leave the server.

### G15. An enrollment code for another server

Someone can put up a QR code that leads the app to their own server, and collect the passwords that drivers type there. The app shows the address and the name of the organization first, but the other server chooses that name. Hand out the code yourself, and tell drivers the address.

### G16. Flaws that nobody reported yet

The scans in CI know only flaws that are public. Some known ones are ignored for a time, each with its reason, in `osv-scanner.toml`.

### G17. What orgs on one server share

No command adds a second org yet, so a server has one. If there were more, an email address could belong to only one user on the whole server, and adding a user would show an admin that another org has that address. The server also shows the name of its first org, and uses that org's sign-in provider for everyone.
