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

External signing is the same feature with a wider audience, not a second system. Internal requests keep working unchanged; new sends from documents and contracts go through the new flow, which accepts internal users as recipients too (picked from users or ProfileIQ, or typed).

1. **Module `modules/esign`** with tables `esign_envelopes` (one send of one document: order, verification, expiry, reminders, hashes before/after), `esign_recipients` (name, email, role Signer/Approver/Viewer/CC, order, status and times, hashed link token, hashed access code, code attempts and lockout), `esign_fields` (signature, initials, date, name, text) and `esign_events` (the audit trail: who, when, IP, device, verification method, document hash; each row chained to the previous by hash).
2. **Links**: 32 random bytes, only the SHA-256 is stored. The link puts the token in the URL fragment (`/sign#<token>`), which browsers never send, and the API takes it in a header, so it never reaches request logs. Resend and email replacement issue a new token, so the old link dies.
3. **Verification**: emailed 6-digit code (10 minutes, 5 tries per code, 30-minute lockout after repeated failures), link only, or a sender-shared access code. Public routes have their own IP rate limit.
4. **Server-side sealing** with `pdfcpu` (new dependency): the server, not the browser, stamps every field, appends a certificate page with the audit trail, embeds the trail as JSON, hashes the result, stores it with `CreateVersion`, and records an HMAC seal over the final hash.
5. **Email**: a send that never logs the body, and attachments (the completed copy).
6. **In-app notifications** for the sender (`esign_notifications`), since there is no notification system yet.
7. **Sweep**: reminders, expiry warnings and expiry on the existing River job; retention purge of signer personal data.
8. **ContractIQ**: a `signed_date` term confirmed on completion through the existing term/key-date/signal path; the signed version becomes current and the contract's read version moves with it, so it is not flagged as changed. Contract screens get "Send for signature" and a signing panel, added beside the deal field, not inside it.

Limits: only PDFs can be sent (fields need pages). The seal is a hash plus server HMAC, not a PKI certificate signature; adding one later needs a certificate and is a decision for the team.
