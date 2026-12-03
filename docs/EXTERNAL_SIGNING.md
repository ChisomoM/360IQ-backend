# External signing: audit and plan

Written before any external signing code. Paths are in this repo unless marked `frontend/`.

## What exists today

- **Internal signing** (`services/signature_service.go`, `handlers/signature.go`, `models/signature.go`): one `signature_requests` row per (document, internal user). It has a message, an expiry, a `sign_order`, one signature box (page, x, y, w, h as 0-1 fractions from the top left), sign/decline, and a "proof" hash of `file_hash|signer_id|unix time`. The signer's browser stamps the PDF with pdf-lib and uploads it as a new document version (`frontend/src/components/signature/SignDocumentModal.tsx`). The server never sees or checks the stamped file. Signers must be users. One box per request, no field types, no roles, no audit of views. Order is enforced at sign time only; later signers are emailed straight away. `AutoExpireRequests` exists but nothing calls it.
- **Saved signatures** (`user_signature*`): PNG data URLs per user, draw/type/image. Internal only.
- **`models.ContractSigner`** links a contract to ProfileIQ contacts who sign. It is a list of names with no status, no link to any signing.
- **Versioning and hashing**: `DocumentService.CreateVersion` writes `document_versions` and moves the document's file, hash and version number. `services.HashFile` gives SHA-256. Upload goes through MinIO (`UploadService`), but only from a multipart file.
- **Encryption**: `is_encrypted` is a flag only. The bytes are not encrypted (see `CONTRACTIQ_AUDIT.md`).
- **Email**: `EmailService.SendHTMLEmail` over SMTP, no attachments. With no SMTP config it **prints the whole body to the log**, which would leak signing links and codes.
- **Audit**: `middleware/audit.go` writes `audit_logs` for authenticated non-GET requests only, with IP and user agent. Public requests are not audited. ContractIQ writes its own system rows into `audit_logs`.
- **Background work**: River periodic jobs in `main.go` (the 10-minute sweep).
- **Request logs** record the full URI, so a token in a URL path or query would be logged.

## What we reuse

Documents, versions and `CreateVersion`; SHA-256 hashing; MinIO storage through `UploadService`; `EmailService`; `audit_logs` (every external-signing event is also written there); the River periodic sweep; the 0-1 top-left field coordinates; the frontend `SignaturePad`, react-pdf viewer and the design-system `StatusBadge`/`formatDate`; ContractIQ's term, key-date and `lead_signals` path for the signing date; the `documents.sign` / `documents.read` permissions and `CanAccessDocument`.

## What we add (one signing system, extended)

External signing is the same feature with a wider audience, not a second system. Every new request, internal or external, is an envelope; internal users are just recipients picked from the users list (see point 7 under the review).

1. **Module `modules/esign`** with tables `esign_envelopes` (one send of one document: order, verification, expiry, reminders, hashes before/after), `esign_recipients` (name, email, role Signer/Approver/Viewer/CC, order, status and times, hashed link token, hashed access code, code attempts and lockout), `esign_fields` (signature, initials, date, name, text) and `esign_events` (the audit trail: who, when, IP, device, verification method, document hash; each row chained to the previous by hash).
2. **Links**: a 256-bit token, HMAC(server key, recipient id | link version); only its SHA-256 is stored, and reminders rebuild the same link without keeping it. The link puts the token in the URL fragment (`/sign#<token>`), which browsers never send, and the API takes it in POST bodies only, so it never reaches request logs. Resend and email replacement issue a new token, so the old link dies.
3. **Verification**: emailed 6-digit code (10 minutes, 5 tries per code, 30-minute lockout after repeated failures), link only, or a sender-shared access code. Public routes have their own IP rate limit.
4. **Server-side sealing** with `pdfcpu` (new dependency): the server, not the browser, stamps every field, appends a certificate page with the audit trail, embeds the trail as JSON, hashes the result, stores it with `CreateVersion`, and records an HMAC seal over the final hash.
5. **Email**: a send that never logs the body, and attachments (the completed copy).
6. **In-app notifications** for the sender (`esign_notifications`), since there is no notification system yet.
7. **Sweep**: reminders, expiry warnings and expiry on the existing River job; retention purge of signer personal data.
8. **ContractIQ**: a `signed_date` term confirmed on completion through the existing term/key-date/signal path; the signed version becomes current and the contract's read version moves with it, so it is not flagged as changed. Contract screens get "Send for signature" and a signing panel, added beside the deal field, not inside it.

Limits: only PDFs can be sent (fields need pages). The seal is a hash plus server HMAC, not a PKI certificate signature; adding one later needs a certificate and is a decision for the team.

## Changes from the owner's review

### Must fix

1. **The sent version is pinned.** At send the envelope stores the document version id (when the version has a row), the storage path, the SHA-256 and the page count. Signers view and sign exactly those bytes (the hash is checked on every read), and sealing starts from them, never from the document's current file. If a new version is uploaded while the envelope is out, the envelope keeps the pinned one and the sender sees "The document changed after sending" with Cancel and resend (a new draft with the same people and fields).
2. **Link scanners.** Opening a link does nothing a scanner could trigger by accident: no code is sent until the person taps "Send me a code", and nobody is marked Viewed until verification passes. With link-only verification, verification is the tap on "Review document". The "link opened" event stays in the trail, but it does not change any status.
3. **Completion runs once.** Each signature is recorded under `SELECT ... FOR UPDATE` on the envelope row. The transaction that records the last signature also sets `completed_at`; that row is the durable marker. After commit an `esign.complete` task keyed by the envelope id is queued on River (unique per key). The sweep queues it again for any envelope with `completed_at` set and not finished, which covers a crash between commit and queueing. Completion is a series of idempotent steps, each recorded on the envelope: seal and store the new version (status Completed, final hash), record the signing on the contract, email the copies. A retry skips the steps already done.
4. **Roles.**
   - *Signer declines / Approver rejects:* the envelope stops (status Declined, reason shown to the sender), everyone who still had something to do is told the request was withdrawn, and the sender is notified in the app and by email.
   - *Viewer:* a view-only link, verified the same way, no action; never blocks completion.
   - *CC:* no link and no email before completion; only the sealed copy at the end.
   - *Sequential order:* only Signers and Approvers form the queue. Viewers are sent their link at send time; CCs wait for the end.
5. **What the signer agreed to is recorded.** The consent statement and the privacy notice are versioned texts in code. The signing page shows them; the signer's request carries the version they saw; the SIGNED / APPROVED event stores both version ids and the SHA-256 of each text. The certificate page prints the texts with their versions and hashes (Electronic Communications and Transactions Act; Data Protection Act).
6. **Email body leak, fixed globally.** `EmailService` without SMTP logs the recipient, subject and the body's length and SHA-256 prefix, never the body, for every email in the app. Signing emails also keep codes and tokens out of subjects. A test sends signing emails through the real `EmailService` without SMTP and checks the log holds neither the token nor the code.
7. **One signing system.** The internal "Request signature" UI now creates envelopes with internal users as recipients. A signed-in user who is a recipient signs from 360IQ itself (My signatures, or the document page): the server opens a signing session for them, recorded as verified by their 360IQ session, with no emailed code. The old `signature_requests` endpoints stay readable and signable, so existing requests still show and can be finished; creating new ones returns 410 Gone with a pointer to the new flow.

### Should improve

8. **Public verify page.** `/sign/verify` in the app: drop in a PDF (hashed in the browser, the file is not uploaded) or paste a SHA-256. `POST /public/esign/verify` answers whether that exact file was sealed by 360IQ, when, and the envelope reference, with no names, emails or titles. The certificate page prints the URL.
9. **Signers from the contract.** On a contract, the recipients are prefilled from `ContractSigner` (the ProfileIQ people named as signers). Each recipient keeps the contract signer it came from; on completion, recipients matched by contact or email are linked back to their contract signer.
10. **Email delivery failures.** An SMTP error when a link is sent sets that recipient to "Email failed" (recorded in the trail, sender notified), and Resend or Replace email is offered. Later bounces cannot be seen over plain SMTP; a bounced address looks like Sent, and reminders and the expiry warning are the fallback.
11. **Retention keeps the proof.** Each event's chain hash covers a hash of its personal fields (name, email, IP, device, details) instead of the fields themselves. The purge, after a configurable period (`ESIGN_RETENTION_DAYS`, default 2555 days for completed and 365 for the rest; **default to be agreed with the team**), replaces those fields with a fixed marker and keeps every hash, so the chain still verifies. The sealed PDF and its certificate are a document version and follow document retention, not envelope retention.
12. **Seal key.** The HMAC key comes from config (`ESIGN_SEAL_KEY`, `ESIGN_SEAL_KEY_ID`; old keys in `ESIGN_SEAL_OLD_KEYS` as `id:key,...` for verifying older seals). Each envelope stores the `seal_key_id`. Sending is refused when no key is configured.
13. **Non-PDF documents.** Choosing a Word or image document says: "Only PDF documents can be sent for signature. Save it as PDF and upload it as a new version." The same text comes from the API.
14. **Mobile signing page.** Large tap targets on fields, "Next field" through the required fields in order, field positions in page fractions so pinch-zoom keeps them right, drawn signatures captured at device pixel ratio, checked at 375 px.

### Later (note only)

- Deals adds `contracts.deal_ref`; when a contract with a deal is signed, Deals will add a timeline entry. The contract's "Signed" change lives in one function, `contracts.Service.RecordSigned`, so that hook goes there.

## Review applied

What changed in the code after the review, point by point. Code is in `modules/esign` unless noted; the frontend is in `frontend/src/components/esign` and `frontend/src/(public)/sign`.

1. **Pinned version.** `Send` stores `original_version_id`, path, SHA-256 and page count; every read for a signer (`readPinned`) and the seal check the hash. The sender's view has `document_changed`, with "Cancel and resend" (`POST /esign/envelopes/:id/restart`: cancel and copy to a new draft).
2. **Link scanners.** `OpenLink` changes nothing and sends nothing; codes go out only from "Send me a code". Viewed is set when verification passes (`startSession`); link-only verification is the "Review document" tap.
3. **Complete once.** Signing and approving lock the envelope row; the last one sets `completed_at` and logs `ALL_SIGNED` in the same transaction, then queues the River task `esign.complete` (unique per envelope). `Complete` runs three recorded steps (`sealed_at`/status, `contract_done_at`, `copies_sent_at`), and the sweep re-queues anything left. Tested with two signers finishing at once.
4. **Roles.** Decline and reject stop the envelope and email everyone still waiting ("Request withdrawn"). Viewers get their link at send; CCs get nothing until the sealed copy; only signers and approvers form the sequential queue.
5. **Consent recorded.** `ConsentText`/`PrivacyText` are versioned in `service.go`; the signer sends the versions they saw (a mismatch is refused), the SIGNED/APPROVED event stores both versions and SHA-256s, and the certificate prints them under "What was agreed".
6. **Email log.** `services/email_service.go` without SMTP logs recipient, subject, body length and a short hash only, for every email. Codes and tokens are never in subjects. Tests: `services/email_service_test.go` and `TestSigningEmailsNeverLogTokenOrCode`.
7. **One signing system.** Internal users are recipients like anyone else (picked from users or ProfileIQ). "My signatures" lists requests for the signed-in user and opens them in-app (`POST /esign/envelopes/:id/recipients/:rid/session`, verified as `APP_SESSION`, no code). `POST /signatures/request` returns 410 Gone; old requests stay listed and signable. The document page's "Request signature" is replaced by "Send for signature".
8. **Verify page.** `/sign/verify` hashes the PDF in the browser and calls `POST /public/esign/check` (named `check`, since `/verify` is the code check). It answers sealed or not, when, the envelope reference, and whether the seal HMAC still checks; nothing else.
9. **Contract signers.** `GET /esign/contract-signers?contract_id=` prefills the recipients; recipients keep `contract_signer_id`, and completion links any others by contact or email.
10. **Email failures.** An SMTP error on a link email sets the recipient to `EMAIL_FAILED`, logs `EMAIL_FAILED` in the trail and notifies the sender; Resend and Replace email work from that state. Bounces after acceptance are not visible over SMTP.
11. **Retention.** Each event's chain hash covers a `personal_hash`; the purge (`ESIGN_RETENTION_DAYS` default 2555, `ESIGN_RETENTION_OPEN_DAYS` default 365, defaults to agree with the team) writes `[removed]` and keeps both hashes, and `VerifyChain` still passes (tested). The sealed PDF is a document version and is not purged.
12. **Seal key.** `ESIGN_SEAL_KEY` (16+ characters) and `ESIGN_SEAL_KEY_ID`, old keys in `ESIGN_SEAL_OLD_KEYS` (`id:key,...`). Each envelope stores `seal_key_id`. Sending is refused without a key, and the server logs a warning at start.
13. **Non-PDF.** The same sentence in the API (`NotPDF`) and in the Send dialog.
14. **Mobile.** Checked in headless Chrome at 375 × 812 at 3× pixel ratio: no horizontal scroll, the token removed from the address bar, codes only on tap, "Next field" in reading order, fields placed in page percentages (zoom keeps them right), tap areas of about 48 px, drawn signatures captured at device pixel ratio, sign, then download of the signer's copy and of the sealed copy.

## Review verified

Each review point and what proves it. "Browser" means checked by hand on a local stack on 2 Dec 2026 (desktop and 375 px phone width, emailed code and link-only verification, two signing rounds). Tests are in `modules/esign`, unless another folder is named.

| # | Point | Proof |
|---|---|---|
| 1 | Pinned version | `TestPinnedVersionAndRestart`. Browser: re-sending a signed document pinned the hash of the signed version. |
| 2 | Link scanners | `TestParallelSigningCompletesSealsAndVersions` (opening the link changes nothing and sends no code; Viewed only after the code), `TestSequentialOrderViewerAndApprover` (link-only: Viewed only after "Review document"). Browser: the token is removed from the address bar and no code is sent before the tap. |
| 3 | Completes once | `TestLastTwoSignersAtOnceCompleteOnce`. Browser: completion sealed, saved version 2 and emailed the copies once. |
| 4 | Roles | `TestDeclineAndRejectStopTheEnvelope`, `TestSequentialOrderViewerAndApprover`; CC gets nothing before completion in `TestParallelSigningCompletesSealsAndVersions`. |
| 5 | Consent recorded | Versions and hashes in the SIGNED event (`TestParallelSigningCompletesSealsAndVersions`), outdated text refused (`TestOutdatedConsentIsRefused`). Browser: the certificate prints both under "What was agreed". |
| 6 | Email log leak | `services/TestEmailWithoutSMTPNeverLogsTheBody`, `TestSigningEmailsNeverLogTokenOrCode`. |
| 7 | One signing system | `handlers/TestOldSignatureRequestEndpointIsRetired` (410), `TestAccessCodeAndAppSession` (in-app signing by session). |
| 8 | Public verify page | `CheckSeal` in `TestParallelSigningCompletesSealsAndVersions`. Browser: the sealed file's hash shows "Sealed by 360IQ", an unknown hash shows "Not a sealed file". |
| 9 | Signers from the contract | `TestContractShowsSignedAndConfirmedTerm`. |
| 10 | Email failures | `TestEmailFailureShowsAndResendWorks`. |
| 11 | Retention keeps the proof | `TestPurgeKeepsTheChain`. |
| 12 | Seal key | Refused without a key (`TestSendRules`), rotation keeps old seals valid (`TestSealKeyRotationKeepsOldSealsValid`). |
| 13 | Non-PDF | `TestSendRules` (`NotPDF`). |
| 14 | Mobile | Browser at 375 px: large fields, "Next field" in order, drawn signature placed correctly in the sealed PDF. Not yet tried on a physical phone. |

## Running it

- Set `ESIGN_SEAL_KEY` (and `ESIGN_SEAL_KEY_ID`) before sending. Links are keyed from `JWT_SECRET`: rotating it invalidates open links.
- Sender API: `/api/v1/esign/...` (`documents.sign` to send and manage, `documents.read` to see). Signer API: `/api/v1/public/esign/...`, POST only, token and session in the body, own rate limit.
- The signing link is `FRONTEND_URL/sign#<token>`; the page reads the fragment and removes it from the address bar.
