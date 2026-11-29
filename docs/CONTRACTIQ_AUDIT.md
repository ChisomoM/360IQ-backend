# ContractIQ: audit of the current document and AI code

Written before any ContractIQ code. Paths are in this repo unless marked `frontend/`.

## How it works today

**Upload.** `POST /documents` goes to `handlers/document.go` `CreateDocument`. The file is stored in MinIO by `services/upload_service.go` `UploadFile`, with the tenant ID as the bucket and `departments/<id>/<uuid>.<ext>` as the key. Then `services/document_service.go` saves the row in `documents`. New versions go into `document_versions` through `CreateVersion`. Views and downloads are written to `document_access_logs`. Access is checked by `services.CanAccessDocument`, which looks at department scope, visibility and owner. A document can already be linked to a company (`modules/profiles/documents.go` `LinkDocument`), and the company page has a Documents tab that follows the same access rules.

**Text extraction.** `services/extraction_service.go` `ExtractText` reads the file back from MinIO and picks a reader by extension: txt, csv, docx, xlsx or pdf. PDFs are read with `ledongthuc/pdf`. The text of all pages is joined into one string, so page numbers are lost.

**AI.** `main.go` builds `FallbackClient(Claude claude-sonnet-4-6 -> Gemini gemini-2.5-flash)` into `services/ai_service.go`, which gives summarise, analyse, chat and predictive analysis. Input is cut to 12,000 characters. Results are returned to the caller and never stored. If the model returns bad JSON, the raw text is used as the summary. CaptureIQ has its own client, `external/clients/media.go` `CaptureAI`. It uses the configured provider and falls back to the other one, reads images and audio (Gemini) and images (Claude), and keeps personal data out of the AI log. `modules/captures/extract.go` turns the model's JSON into key, value and confidence for each field and caps the confidence of anything it doubts. The CaptureIQ inbox and review lead to `confirm.go`, which writes `lead_signals` with source trust, trust basis, AI confidence and origin.

**Other services.** `middleware/audit.go` logs every non-GET request. `services/email_service.go` sends SMTP mail. `main.go` already runs a 10-minute background ticker for CaptureIQ.

## Not as described in the brief

- **Hashing:** `file_hash` exists as a field but is never filled on upload. `CreateVersion` has a "Todo: implement hashing".
- **Encryption:** `is_encrypted` is only a flag. The file bytes are not encrypted, and MinIO is not asked for server-side encryption.
- **Retention:** `retention_period` and `scheduled_deletion` exist, but nothing acts on them.
- **In-app notifications:** there are none. Workflows only send email.

ContractIQ will compute a SHA-256 for contract files. Fixing encryption and retention for all documents is separate work, and a decision for the team.

## What can be reused as is

- The upload path, versions, access rules, access logs and the company-document link.
- `CaptureAI` as the only AI client for ContractIQ. It already handles fallback and media and keeps personal data out of the logs. Gemini accepts `application/pdf` inline, which covers scanned contracts.
- The CaptureIQ extraction pattern: strict JSON, a confidence for each field, and a cap on doubtful values.
- The CaptureIQ review pattern: confirm, edit or reject each item; user values beat AI values.
- `lead_signals` as the signal store, the audit middleware, `EmailService` and the background ticker.

## What is missing

1. **Pages and citations.** Add a page-aware text extractor that keeps page breaks. The model must return, for each term: the value, a verbatim quote, the page, the clause and a confidence. The server checks that the quote really appears on that page. A term whose quote cannot be found is marked uncertain, and a term with no quote is dropped.
2. **Scanned files.** When a PDF yields almost no text, send the PDF itself to Gemini through the existing media call and ask for the text page by page. A Claude fallback for PDFs needs a small change to the Claude media call (a `document` block), since it only takes images today.
3. **Long contracts.** The 12,000 character cut is too small for contracts. Use a larger limit for contract extraction and split very long files by pages.
4. **Dates and amounts.** The model returns both the quoted text and a normalised value. The server parses dates and ZMW amounts itself. If parsing fails, or the value doesn't match the quote, the term is shown as uncertain.
5. **Contract data.** New tables: `contracts` (one per document, company, deal ID, status), `contract_signers`, `contract_terms` (value, quote, page, clause, confidence, review state, who confirmed) and `contract_alerts`.
6. **Review screen.** A review screen like the CaptureIQ inbox. If extraction fails, a form for entering the terms by hand, on the same contract.
7. **Key dates.** Computed from confirmed values first and AI values second, with AI values marked. Notice deadline = end date minus notice period.
8. **Alerts.** A sweep on the existing ticker sends email and creates in-app alerts before the notice deadline and before expiry. In-app alerts need a small `contract_alerts` inbox, because there is no notification system yet.
9. **Signals.** Write confirmed terms to `lead_signals` with source CONTRACT and trust 0.95. That table is keyed on `capture_id`, so it needs a nullable `contract_id` and a looser unique index. Category tags (Financial, Longevity, Strategic, Risk) need to be agreed with the ValueIQ owner.

## Where we extend, and what we will not touch

New code goes in `modules/contracts` (backend) and `frontend/src/(admin)/admin/contracts` plus a Contracts section component on the company page. Existing pieces get small, additive extensions: a page-aware function next to `ExtractText`, PDF support in the Claude media call, and a `contract_id` column on `lead_signals`. No changes to the document endpoints, the upload handler, the summarise/analyse/chat prompts, CaptureIQ behaviour or the document access rules. A contract is a normal document with a contract layer on top.
