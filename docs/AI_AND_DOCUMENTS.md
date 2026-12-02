# AI and documents guide

This describes the code as of 30 November 2026. When wiring in `main.go` changes, update the "Not wired yet" notes.

## In plain English

- Claude is the only AI model the app uses. It summarises and analyses documents, answers chat messages, reads captured notes and business cards, and reads scanned pages.
- Voice recordings are turned into text by a Whisper server that we host ourselves. Claude then reads the transcript.
- Each model call is recorded with its token counts and estimated cost.
- If no Claude key is set, the app still starts. AI endpoints answer "not configured" and captures are kept for manual review.
- If no Whisper server is set, voice capture is unavailable.
- Anything the AI suggests as a "proposal" waits for a person to approve or deny it.
- ResearchIQ writes a report on a company from the web and from documents, within spending limits, suggests record updates, and says what the findings mean for your business.
- ContractIQ reads contracts with Claude.

## Technical overview

| Part | Package | Role |
|---|---|---|
| Model port | `internal/llm` | The only way to call Claude. One call is one model turn |
| Speech to text | `internal/stt` | Client for an OpenAI-compatible Whisper server |
| Document AI | `services/ai_service.go` | Summary, analysis, predictive analysis, chat |
| Document knowledge | `modules/docknow` | Per-page text, full-text search, access-checked reads |
| Proposals | `modules/proposals` | Review lifecycle for AI suggestions |
| Captures | `modules/captures` | Leads from a form, card photo, voice debrief or note |
| Agent runtime | `modules/agents` | Durable runs queued with River on Postgres |
| ResearchIQ | `modules/research` | The research report, its section agents and approval hooks |
| ContractIQ | `modules/contracts` | Contract reading, key dates and reminders |

## Configuration

| Environment name | Meaning | When empty |
|---|---|---|
| `CLAUDE_API_KEY` | Anthropic API key | AI features are unavailable |
| `CLAUDE_BASE_URL` | Alternative API address | SDK default |
| `CLAUDE_TIMEOUT_SECONDS` | Limit for one non-streaming attempt | 90 |
| `CLAUDE_MAX_RETRIES` | SDK retries | 2 |
| `AI_MODEL_LOOP` | Model for chat and agent loops | `claude-sonnet-5-5` |
| `AI_MODEL_EXTRACT` | Model for structured extraction | `claude-sonnet-5-5` |
| `AI_MODEL_CLASSIFY` | Model for cheap classification | `claude-haiku-5-5` |
| `WHISPER_BASE_URL` | Address of the Whisper server | Voice capture is unavailable |
| `WHISPER_MODEL` | Transcription model | `Systran/faster-whisper-small` |
| `WHISPER_API_KEY` | Bearer token, if the server needs one | No token is sent |
| `RESEARCH_AUTO_ON_CREATE` | Start research when a user creates a company or confirms a capture for one | `true` |
| `RESEARCH_RUN_CAP_USD` | Most one research report may spend, over all its sections | 3.00 |
| `RESEARCH_COMPANY_CAP_USD` | Most one company may spend in 30 days | 10.00 |

## Claude port (`internal/llm`)

- Built on the official Go SDK (`anthropic-sdk-go/v2`), using the Beta Messages surface.
- A request with `MaxTokens` above 16,000 is streamed.
- Supports structured output (JSON schema), client tools, server web search and web fetch with use limits, prompt cache breakpoints, refusal fallbacks and Files API uploads. Effort may be empty, `low` or `medium`.
- Errors have a stable kind: `retryable`, `refusal`, `fatal`, `not_configured` or `cancelled`. API error messages carry the status, type and request id, never the response body.
- Each `Turn` and file upload writes one row to `ai_calls`: tenant, user, feature, run, model, token counts including cache, web searches and fetches, cost in micro-USD, error kind, duration and time. A failed ledger write is logged and does not fail the call.
- Cost comes from a price table in `internal/llm/prices.go`. Some cache prices there are marked to be verified against the pricing page. A model missing from the table is costed at zero, apart from web searches.

## Speech to text (`internal/stt`)

- Posts audio to `{WHISPER_BASE_URL}/v1/audio/transcriptions` and returns text with timed segments.
- Default limits: 25 MB per recording and a 180 second request timeout.
- Errors distinguish an unavailable server, a recording with no speech and a recording that is too large.

## Document API

All endpoints are under `/api/v1` and need `Authorization: Bearer {token}`. The tenant is taken from the token.

### Response format

```json
{ "status": 0, "message": "success", "data": {} }
```

`status` is 0 for success and 1 for an error. On an error `message` explains it and `data` is null.

### Documents

| Method and path | Permission | Notes |
|---|---|---|
| `GET /documents` | `documents.read` | Filters: `department_id`, `document_type`, `status`, `category`, `search`. Results follow document visibility |
| `POST /documents` | `documents.create` | Multipart form, see below |
| `GET /documents/:id` | `documents.read` | 403 if the user may not view it |
| `PATCH /documents/:id` | `documents.update` | |
| `DELETE /documents/:id` | `documents.delete` | Soft delete |
| `GET /documents/:id/versions` | `documents.read` | |
| `POST /documents/:id/versions` | `documents.update`, `documents.sign` or `documents.read` | The user must also be the owner, a designated signer or hold `documents.update` |
| `GET /documents/:id/download` | `documents.read` or `documents.sign` | |
| `GET /documents/:id/access-logs` | `documents.read` | |

Create form fields: `file` (required), `title`, `description`, `document_type`, `category`, `visibility_level`, `tags` (JSON array), `department_id` or `department_ids[]`, `is_encrypted`.

Allowed upload types: `.jpg`, `.jpeg`, `.png`, `.pdf`, `.docx`, `.doc`, `.xlsx`, `.xls`, `.csv`, `.pptx`, `.txt`. Maximum size: 50 MB.

## Document AI

All of these need `documents.read`. Where an endpoint reads a stored document, the user must also be able to open that document, otherwise the answer is 404.

| Method and path | What it does |
|---|---|
| `POST /documents/:id/summarize` | Returns `summary`, `key_points`, `doc_type`, `language` |
| `POST /documents/:id/analyze` | Returns `insights`, `themes`, `entities`, `sentiment`, `action_items` |
| `GET /documents/:id/chart-data` | Spreadsheet data (`.xlsx`, `.xls`, `.csv`). No model call. Optional `?sheet=` |
| `POST /documents/compare` | Compares 2 to 4 spreadsheets (`document_ids`). No model call |
| `POST /ai/chat` | Body: `message`, `history` (list of `role` and `content`), optional `document_id`. Returns `message` |
| `POST /ai/predictive-analysis` | Body: `chart_data` (required), `document_title`, `document_id`, `metrics_context`, `analysis_context`. Returns `summary`, `key_predictions`, `anomalies_and_risks`, `recommendations`, `confidence_indicators` |

`POST /chat/details` also runs the summary and analysis calls for a document the user can open.

How it works:

- Summary, analysis and document chat read text from `.txt`, `.csv`, `.docx`, `.doc`, `.xlsx`, `.xls` and `.pdf` through `services.ExtractionService`. They do not use the scanned page reading described under document knowledge. Summary and analysis need at least 10 characters of text.
- Document text is cut at 400,000 characters and marked as truncated. Chart data for predictive analysis is cut at 100,000 characters.
- Summary, analysis and predictive analysis use structured output on the extract model. Chat uses the loop model and sends the history as real conversation turns. In document chat the system prompt is cached.
- `document_id` in predictive analysis is only passed to the model as a label. The document is not read.
- All these calls are marked sensitive. Ledger features: `documents.summarize`, `documents.analyze`, `documents.predict`, `chat.reply`.

| Status | Meaning for AI calls |
|---|---|
| 422 | The model declined the content, or text could not be extracted |
| 503 | Not configured, or temporarily unavailable (then with `Retry-After: 30`) |
| 500 | Any other failure |

## Document knowledge (`modules/docknow`)

In plain English: the app keeps the text of each document page by page, so it can search documents and check quotes against them. Typed text is saved at upload without AI. Scanned pages and images are read by Claude the first time someone needs them.

Technical:

- After a document or new version is uploaded, text that needs no model is extracted in the background (at most 2 at a time). Scanned pages and images are saved as `pending`.
- Each PDF page is judged separately. It counts as scanned if it has under 20 letters or digits, or at least 500,000 image pixels.
- `ReadPages` returns up to 50 pages and never returns a pending page as text. Claude reads pending pages in batches of 20, up to page 600. PDFs over 20 MB are sent through the Files API.
- Supported: PDF, `.txt`, `.md`, `.csv`, `.docx`, `.doc`, `.xlsx`, `.xls`, `.pptx` (slide text, not speaker notes), PNG and JPEG.
- `Search` is Postgres full-text search over current versions the user may open. It only finds text already stored, and there are no embeddings. Documents uploaded before upload-time extraction are not found until they have been read.
- Ledger features: `documents.extract`, `documents.file_upload`.
- No HTTP route calls `Search` or `ReadPages` directly. Proposals use the stored text to check quotes.

## Captures (`modules/captures`)

Routes are in `routes/capture_routes.go`.

- A typed note goes straight to Claude. A card photo (JPEG, PNG or WebP, up to 5 MB) is read by Claude as an image.
- A voice debrief (up to 15 MB) is transcribed by Whisper, the transcript is saved, the audio is deleted, then Claude extracts the fields.
- Voice is offered only when Whisper, Claude and file storage are all available.
- A failed AI step keeps the raw material and can be retried (up to 5 attempts). Error codes include `refused`, `too_large`, `transcription_unavailable`, `no_speech`, `not_configured`, `timeout` and `provider_error`.
- The result is reviewed by a person before it is confirmed.
- The AI step runs in the background on the River queue. Create, retry and transcript answer at once with status `PROCESSING`, and the screen polls until it changes. With no model configured, the answer is returned immediately.

## Proposals (`modules/proposals`)

In plain English: the AI suggests, with a stated confidence and its sources. A person edits, approves or denies. Only approval changes anything.

| Method and path | Effect |
|---|---|
| `GET /proposals` | List. Filters: `status`, `type`, `feature`, `subject_kind`, `subject_id`, `run_id`, `limit`, `offset` |
| `GET /proposals/:id` | One proposal |
| `PUT /proposals/:id` | Save an edit (`edited`) |
| `POST /proposals/:id/approve` | Apply through the hook for that type (optional `edited`, `reason`) |
| `POST /proposals/:id/deny` | Delete the proposal |

- All need `documents.read`. Editing, approving and denying also need the permission of the proposal type, and lists show only types the user has that permission for. Proposals citing documents the user cannot open are hidden.
- Confidence is advice for the reviewer (bands `LOW`, `MEDIUM` from 0.4, `HIGH` from 0.75). It does not feed any score or automatic decision.
- An exact repeat of an approved proposal is refused. A denied proposal may be proposed again.
- Approval hooks exist for the research types listed under ResearchIQ.
- A proposal about a company or person includes `subject_name` for viewers with `profiles.view`. A hook may ask for every view to be audited.

## Agent runtime (`modules/agents`)

`main.go` builds the engine, opens the River queue and starts the workers. The queue also runs capture processing. A periodic job (`captures.media_sweep`, every 10 minutes) removes capture files that are due for deletion. Tenant ids must be UUIDs for agent runs (capture processing accepts any tenant id). To move a tenant to a UUID, see `doc/runbooks/tenant-id-migration.md` at the project root.

`modules/agents/tools` registers read tools over company and person profiles and over documents, each limited to what the run's user may see. It also provides a builder for propose tools and the web access settings: social sites either blocked entirely, or shown in search results but never fetched. No tool writes data directly.

Model calls a tool makes itself, such as reading a scanned page, are counted in the run's budget and cost.

The registered agents are `research.brief`, `research.company`, `research.people`, `research.news`, `research.risk` and `research.social`. The queue runs 6 agent runs at once, at most 3 per tenant.

## ResearchIQ (`modules/research`)

In plain English: one research request makes a report with six parts: the company, the people, latest news, risks and scandals, social headlines, and "For you", which says what the findings mean for your business. Each finding shows its sources. Suggested changes to records, including contact details, wait for a person to approve them.

| Section | Share of the report budget | Searches / fetches | Reads |
|---|---|---|---|
| `company` | 20% | 8 / 8 | Web, documents, public record fields |
| `people` | 24% | 10 / 8 | Web, linked people, PEP check |
| `news` | 20% | 8 / 6 | Web |
| `risk` | 16% | 8 / 6 | Web |
| `social` | 10% | 8 / 2 | Search headlines from social sites. Social pages are never fetched |
| `brief` ("For you") | 10% | none | Findings and CRM. Notes, needs, history and signals only if the starter has `profiles.view_sensitive` |

- The five web sections run side by side. The brief starts after they end, and is skipped if the report was cancelled or nothing was found.
- Web sections never receive CRM notes, needs, history or contact details, because they can put text into web searches.
- A finding whose quote is not in the stored page text is refused. A finding from a source with no readable text (search results, social) is stored as not verified.
- The brief learns about your business from the organisation name, the onboarding industries and the "About your business" text. No industry is hard coded.
- Research starts by itself when a company is created, and when a capture with a company is confirmed if no report was made in the last 30 days.
- One unfinished report per company. No report starts with less than 0.50 USD left under the company cap.

| Method and path (under `/api/v1/research`) | Permission |
|---|---|
| `GET /companies/:id` (newest report, history, spend) | `profiles.view` |
| `POST /companies/:id/runs` (start a report) | `profiles.manage` |
| `GET /reports/:id` | `profiles.view` |
| `POST /reports/:id/cancel` | `profiles.view`, and only the starter or an admin |
| `GET /runs/:id` (one section's log) | `profiles.view` |
| `GET /settings` | `profiles.view` |
| `PUT /settings` (`about`) | `system.settings` |

| Suggestion type | Needed to decide it |
|---|---|
| `research.field`, `research.person`, `research.signal` | `profiles.manage` |
| `research.contact` (email, phone, job title, LinkedIn profile) | `profiles.view_sensitive` |
| `research.note` (only suggestions made before reports) | `profiles.view_sensitive` |
| `research.pep` (possible politically exposed person) | `research.pep`, plus a reviewer note |

- Without `profiles.view_sensitive`, the brief is hidden and contact details in findings are masked.
- Findings citing a document the viewer cannot open are left out.
- People without `research.pep` do not see PEP suggestions, or the searches and summary of a run that checked for one.
- Reviewing suggestions also needs `documents.read`.
- Full contract: `doc/plans/research-report-contract.md` at the project root.

## ContractIQ (`modules/contracts`)

Contracts are read by Claude on the extract model, with PDF and image files sent as they are. The call is marked sensitive and recorded as `contracts.read`.

## Tracing and cost reports

Agent runs, model calls and tool calls are recorded as OpenTelemetry spans without content or personal data. No exporter is configured, so nothing is sent anywhere.

Cost reports need `system.settings` and cover only the caller's tenant, under `/api/v1/ai-costs`: `GET /tenant`, `GET /features`, `GET /companies`, `GET /runs` and `GET /runs/:id`. Amounts are in micro US dollars. Cost is tied to a company only when an agent run was about that company.
