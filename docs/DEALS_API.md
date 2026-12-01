# Deals: data model and API contract

Status: **published for other modules to build against.** Field names, paths and
codes below are the contract. Additions may come; nothing listed here will be
renamed or removed without notice. Code lives in `modules/deals` (backend) and
`frontend/src/(admin)/admin/deals` plus `frontend/src/components/deals`.

A deal is one opportunity with one company. It has a stage, a value in its own
currency, a buying committee of people from ProfileIQ, a timeline (the same
`profile_interactions` timeline CaptureIQ writes to) and a full stage history.

## What it builds on

| Need | Reused | Change to the existing module |
|---|---|---|
| Company, people, buying role | ProfileIQ `accounts`, `contacts`, `profiles.BuyingRoleValues` | Company and person merges also move `deals.account_id` and `deal_contacts.contact_id` |
| Lead source | CaptureIQ `captures` (confirmed leads) | None |
| Timeline | `profile_interactions` | New nullable column `deal_id`; deal entries on a company timeline are shown only to people who may see that deal |
| Signals | `lead_signals` | New origin kind `DEAL`; deal signals are masked in `/captures/signals` for people without `deals.view_value` |
| Contract link | ContractIQ `contracts` | New nullable column `deal_ref` (uuid); `deal_id` text kept |
| Roles, scoping | RBAC permissions, department scoping (`services.GetEffectiveDepartmentIDs`) | New permission codes, below |
| Audit | `audit_logs` (middleware plus explicit rows) | None |

## Data model

All tables are tenant scoped (`tenant_id`), use uuid ids, `created_at`, `updated_at` and soft delete `deleted_at`.

### `deals`

| Column | Type | Notes |
|---|---|---|
| `reference` | text | Human id, `DEAL-1001`, unique per tenant, never reused. Shown in mono type. |
| `title` | text | Required, at most 200 characters |
| `account_id` | uuid | The company. Required, a live (not merged) company |
| `owner_id` | uuid | A user. Defaults to the creator |
| `department_id` | uuid null | The owner's primary department when the owner was set. Used for scoping |
| `stage_id` | uuid | Current stage (`deal_stages.id`) |
| `stage_entered_at` | timestamptz | When the deal entered its current stage. Always equal to the latest `deal_stage_changes.moved_at` |
| `amount_minor` | bigint null | Value in minor units (ngwee, cents). Null when unknown |
| `currency` | text | `ZMW` (default), `USD`, `GBP`, `EUR`, `CNY` |
| `expected_close_date` | date null | |
| `close_date` | date null | The date the deal was won or lost |
| `next_step` | text | Free text, at most 500 characters |
| `next_step_date` | date null | |
| `competitors` | text | JSON array of names |
| `loss_reason_id` | uuid null | `deal_loss_reasons.id`, set only while the deal is Lost |
| `loss_note` | text | Optional detail on the loss |
| `source` | text | How the deal was created: `COMPANY`, `CAPTURE`, `TRAJECTORY`, `BOARD`, `MANUAL` |
| `lead_capture_id` | uuid null | The CaptureIQ capture the deal came from |
| `lead_source` | text | Where the lead came from, for example the capture's event name |
| `created_by` | uuid | |

The main contact is not a column: it is the committee member with `is_main`.
The contract link is not a column either: it is `contracts.deal_ref`.

### `deal_contacts` (buying committee)

| Column | Type | Notes |
|---|---|---|
| `deal_id` | uuid | |
| `contact_id` | uuid | A ProfileIQ person |
| `role` | text | One of `profiles.BuyingRoleValues` (`DECISION_MAKER`, `INFLUENCER`, `USER`, `PROCUREMENT`, `CHAMPION`, `BLOCKER`, legacy `ECONOMIC_BUYER`, `GATEKEEPER`). Defaults to the person's own buying role. It is the role on this deal; the person's profile is not changed |
| `is_main` | bool | At most one per deal (partial unique index) |
| `added_by` | uuid | |

### `deal_stages` (configuration, per tenant)

| Column | Type | Notes |
|---|---|---|
| `key` | text | Stable code. Defaults: `NEW_LEAD`, `QUALIFIED`, `PROPOSAL`, `NEGOTIATION`, `WON`, `LOST`. Added stages get `CUSTOM_<n>`. Unique per tenant |
| `name` | text | Shown name. Open stages can be renamed |
| `kind` | text | `OPEN`, `WON` or `LOST`. Exactly one `WON` and one `LOST` per tenant |
| `position` | int | Order. Open stages come first in any order; `WON` and `LOST` are always the last two |
| `required_fields` | text | JSON array of gate fields (below) a deal needs to enter this stage |
| `probability` | int null | 0 to 100, for forecasting. Defaults 10, 25, 50, 75, 100, 0 |

Default stages are created the first time a tenant uses deals. Admins add, rename,
reorder and remove open stages; a stage with deals in it cannot be removed. Won and
Lost cannot be removed, renamed or moved. Lost always requires `loss_reason`.

### Gate fields

| Code | Label | Met when |
|---|---|---|
| `main_contact` | Main contact | A committee member is marked main |
| `value` | Value | `amount_minor` > 0 |
| `next_step` | Next step and date | `next_step` and `next_step_date` are both set |
| `expected_close_date` | Expected close date | set |
| `close_date` | Close date | set |
| `loss_reason` | Loss reason | `loss_reason_id` is set |
| `competitors` | Competitors | at least one competitor |

Default gates: Qualified `main_contact`; Proposal `value`, `next_step`; Negotiation
`value`, `expected_close_date`; Won `value`, `close_date`; Lost `loss_reason`.

### `deal_stage_changes` (history, append only)

| Column | Type | Notes |
|---|---|---|
| `deal_id` | uuid | |
| `from_stage_id` | uuid null | Null for the row written when the deal is created |
| `to_stage_id` | uuid | |
| `from_stage_name`, `to_stage_name` | text | Names at the time of the move, so a later rename does not rewrite history |
| `to_stage_kind` | text | `OPEN`, `WON`, `LOST` at the time of the move |
| `moved_by` | uuid | |
| `moved_at` | timestamptz | |
| `amount_minor`, `currency` | | The deal's value at the time of the move, for forecasting |
| `override` | bool | A manager moved the deal past a gate |
| `override_reason` | text | Required when `override` |
| `missing_fields` | text | JSON array of the gate fields that were overridden |

Every create and every stage change writes one row in the same transaction as the
deal update, with the deal row locked. `deals.stage_entered_at` is the newest row's
`moved_at`. Days in stage and deal age are worked out from these rows (see below).

### `deal_loss_reasons` (configuration, per tenant)

`label`, `position`, `archived`. Defaults: Price, Chose a competitor, No budget,
No decision, Timing, Requirements not met, Other. Archived reasons stay on old deals
but cannot be chosen.

### `deal_settings` and `currency_rates`

`deal_settings`: one row per tenant, `base_currency` (`ZMW`).

`currency_rates`: `currency`, `rate` (numeric: 1 unit of the currency in base
currency), `effective_date`, `set_by`. Unique per tenant, currency and date. The
rate used on a day is the newest one with `effective_date` on or before that day.
Rates are entered by hand by admins. There is no external rate service.

### `deal_answers` (room for qualification, not used yet)

`deal_id`, `key` (`BUDGET`, `NEED`, `TIMELINE`, more later), `value`, `source`,
`answered_by`, `answered_at`. Read in the deal detail as `qualification`; there is
no write endpoint yet. Hallmark and grading are not part of this work.

### Changes to existing tables

- `profile_interactions.deal_id uuid null`, indexed.
- `contracts.deal_ref uuid null`, indexed. On start, contracts whose typed `deal_id`
  equals a deal's `reference` (case and spaces ignored) **and** whose company is the
  deal's company are linked to that deal. Others keep their typed id until someone
  picks the deal.
- `lead_signals` rows with `origin_kind = 'DEAL'`.

## Access, masking and audit

Permissions (granted once per tenant, like ContractIQ):

| Code | Allows | super_admin | admin | user |
|---|---|---|---|---|
| `deals.view` | See deals in your scope | yes | yes | yes |
| `deals.manage` | Create and edit deals, move stages, committee, notes | yes | yes | yes |
| `deals.view_value` | See amounts and totals. Without it they are masked | yes | yes | yes |
| `deals.view_all` | See every deal in the organisation | yes | yes | no |
| `deals.override_gate` | Move a deal past a gate, with a reason | yes | yes | no |
| `deals.configure` | Stages, gates, loss reasons, exchange rates | yes | yes | no |

`profiles.view` is also needed on every deal route, because deals show companies and people.

**Scope.** A user sees a deal when they own it, when its department is one of their
departments, or when they have `deals.view_all` (or see all departments). A deal
outside a user's scope answers 404, as if it did not exist.

**Masking.** Without `deals.view_value`: `amount` is null, `amount_display` is
`ZMW •••••`, `value_masked` is true, totals are null, and filtering or sorting by
value is refused (400), so values cannot be guessed through filters. Contact
details of committee members follow `profiles.view_sensitive` as on the profile
pages. Timeline summaries written by deals never contain amounts.

**Audit.** Every change is audited (action names below) with ids and field names,
never values. Opening a deal is audited as `DEAL_VIEW`. A gate override writes
`DEAL_GATE_OVERRIDE` in the same transaction as the move.

## Currency rules

- Currencies: `ZMW`, `USD`, `GBP`, `EUR`, `CNY`. ZMW is the default and the base.
- Every amount is shown with its code first: `ZMW 1,200,000`, `USD 40,000`. Two
  decimals only when there are cents: `USD 40,000.50`.
- A deal always keeps and shows its own currency.
- Totals across deals are converted to the base currency with today's rates and are
  marked `approximate: true`. Deals in a currency with no rate are left out of the
  total and listed in `unconverted`.

## Days in stage and age

Dates are counted in whole days in Africa/Lusaka.

- `days_in_stage`: from the day the deal entered its current stage to today.
- `age_days`: from the day the deal was created to today, or to the day it entered
  Won or Lost.
- In the history, each row has `days_in_stage`: the days until the next move (or
  until today for the current stage).

## REST API

Base path `/api/v1`. Responses use the usual envelope
`{ "status": 0, "message": "success", "data": ... }`; errors are
`{ "status": 1, "message": "...", "data": null | {...} }`.

Amounts in requests are numbers in major units with at most two decimals
(`1200000`, `40000.5`). Dates are `YYYY-MM-DD`.

### Deal object

```json
{
  "id": "3f0c…",
  "reference": "DEAL-1001",
  "title": "Site safety equipment 2027",
  "company": { "id": "…", "name": "Mukuba Copper Ltd" },
  "main_contact": { "id": "…", "name": "Bwalya Mwansa" },
  "owner": { "id": "…", "name": "Chipo Banda" },
  "stage": { "id": "…", "key": "PROPOSAL", "name": "Proposal", "kind": "OPEN", "position": 2 },
  "status": "open",
  "amount": 1200000,
  "currency": "ZMW",
  "amount_display": "ZMW 1,200,000",
  "value_masked": false,
  "base_amount": 1200000,
  "base_amount_display": "ZMW 1,200,000",
  "expected_close_date": "2026-12-31",
  "close_date": null,
  "next_step": "Send revised quote",
  "next_step_date": "2026-12-08",
  "competitors": ["Example Safety Ltd"],
  "loss_reason": null,
  "loss_note": "",
  "source": "CAPTURE",
  "lead_source": "Mulungushi Expo 2026",
  "lead_capture_id": "…",
  "stage_entered_at": "2026-11-20T09:12:00Z",
  "days_in_stage": 11,
  "age_days": 25,
  "created_at": "2026-11-06T08:00:00Z",
  "updated_at": "2026-11-20T09:12:00Z"
}
```

`status` is `open`, `won` or `lost` (the stage kind). `base_amount` is the
approximate value in the base currency, null when there is no rate or the value is
masked. `loss_reason` is `{ "id", "label" }` or null.

The detail (`GET /deals/:id`) adds:

```json
{
  "committee": [
    { "contact_id": "…", "name": "Bwalya Mwansa", "job_title": "Head of Procurement",
      "email": "b•••@m•••.com", "role": "DECISION_MAKER", "is_main": true }
  ],
  "history": [
    { "id": "…", "from_stage": null, "to_stage": { "id": "…", "name": "New lead", "kind": "OPEN" },
      "moved_by": "Chipo Banda", "moved_at": "…", "days_in_stage": 3,
      "override": false, "override_reason": "", "missing_fields": [] }
  ],
  "gates": [
    { "stage_id": "…", "name": "Negotiation", "kind": "OPEN", "missing": [ { "field": "expected_close_date", "label": "Expected close date" } ] }
  ],
  "next_stage": { "id": "…", "name": "Negotiation", "missing": [ … ] },
  "contracts": [ { "id": "…", "title": "Supply agreement", "status": "active" } ],
  "qualification": [],
  "can": { "edit": true, "move": true, "override_gate": false, "view_value": true }
}
```

`gates` lists what is missing for every stage; `next_stage` is the next open stage
in order (or Won when the deal is in the last open stage), null for closed deals.
That is the "what is missing to move forward" panel. `contracts` lists only
contracts the caller may open.

### Endpoints

| Method and path | Permission | What it does |
|---|---|---|
| `GET /deals/meta` | view | Stages (ordered, with gates), loss reasons, currencies, base currency, gate field labels, buying roles, the caller's `can` flags |
| `GET /deals` | view | List, see filters. `{ items, total, page, page_size }` |
| `GET /deals/summary` | view | Counts and approximate totals, same filters as the list |
| `POST /deals` | manage | Create |
| `GET /deals/:id` | view | Detail. Audited as `DEAL_VIEW` (not with `?poll=1`) |
| `PATCH /deals/:id` | manage | Edit fields (not the stage) |
| `DELETE /deals/:id` | manage | Remove (soft delete) |
| `POST /deals/:id/move` | manage | Move to a stage, through its gate |
| `POST /deals/:id/contacts` | manage | Add a committee member |
| `PATCH /deals/:id/contacts/:contactId` | manage | Change role or make main |
| `DELETE /deals/:id/contacts/:contactId` | manage | Remove from the committee |
| `GET /deals/:id/timeline` | view | Timeline, newest first, paged |
| `POST /deals/:id/notes` | manage | Add a note, call, meeting or email to the timeline |
| `GET /deals/settings` | view | Stages with gates, loss reasons, base currency and rates (current and past) |
| `POST /deals/stages` | configure | Add an open stage |
| `PUT /deals/stages/order` | configure | Reorder open stages |
| `PUT /deals/stages/:id` | configure | Rename, set gates, set probability |
| `DELETE /deals/stages/:id` | configure | Remove an empty open stage |
| `POST /deals/loss-reasons` | configure | Add a loss reason |
| `PUT /deals/loss-reasons/:id` | configure | Rename or archive |
| `POST /deals/rates` | configure | Add or replace the rate for a currency and date |
| `DELETE /deals/rates/:id` | configure | Remove a rate |

### List filters (`GET /deals`, `GET /deals/summary`)

| Query | Meaning |
|---|---|
| `q` | Title, reference or company name contains |
| `stage_id` | Comma separated stage ids |
| `status` | `open`, `won`, `lost` |
| `owner_id` | A user id, or `me` |
| `company_id` | |
| `currency` | One code |
| `min_value`, `max_value` | In `currency` when it is given, otherwise approximate base currency. Refused without `deals.view_value` |
| `close_from`, `close_to` | Expected close date for open deals, close date for closed deals |
| `sort` | `updated` (default), `close`, `value`, `stage`, `age`. Prefix `-` for descending. `value` needs `deals.view_value` |
| `page`, `page_size` | Page size at most 200 (default 50) |

Summary answer:

```json
{
  "base_currency": "ZMW",
  "approximate": true,
  "rates_as_of": "2026-12-01",
  "value_masked": false,
  "open":  { "count": 12, "total": 5400000, "total_display": "ZMW 5,400,000" },
  "won":   { "count": 3,  "total": 2100000, "total_display": "ZMW 2,100,000" },
  "lost":  { "count": 2,  "total": 300000,  "total_display": "ZMW 300,000" },
  "by_stage": [ { "stage_id": "…", "name": "Proposal", "kind": "OPEN", "count": 4, "total": 1800000, "total_display": "ZMW 1,800,000" } ],
  "by_currency": [ { "currency": "USD", "count": 2, "amount": 80000, "amount_display": "USD 80,000" } ],
  "unconverted": [ { "currency": "CNY", "count": 1 } ]
}
```

### Create (`POST /deals`)

```json
{
  "title": "Site safety equipment 2027",
  "company_id": "…",
  "source": "COMPANY",
  "capture_id": "…",
  "stage_id": "…",
  "owner_id": "…",
  "amount": 1200000,
  "currency": "ZMW",
  "expected_close_date": "2026-12-31",
  "next_step": "Send revised quote",
  "next_step_date": "2026-12-08",
  "competitors": ["Example Safety Ltd"],
  "lead_source": "Mulungushi Expo 2026",
  "main_contact_id": "…",
  "committee": [ { "contact_id": "…", "role": "INFLUENCER" } ]
}
```

Only `title` and either `company_id` or `capture_id` are required. With
`capture_id` (a confirmed CaptureIQ lead), the company, main contact and lead source
come from the capture when not given, `source` is `CAPTURE`, and the capture's
timeline entry is attached to the deal. `stage_id` defaults to the first open stage;
creating straight into a later stage goes through that stage's gate. Answers `201`
with the deal detail.

### Edit (`PATCH /deals/:id`)

Any of: `title`, `owner_id`, `amount` (null clears), `currency`,
`expected_close_date`, `close_date`, `next_step`, `next_step_date`, `competitors`,
`lead_source`, `loss_reason_id`, `loss_note`. Clearing a field the current stage
requires is refused with the gate answer below.

### Move (`POST /deals/:id/move`)

```json
{
  "stage_id": "…",
  "fields": { "amount": 1200000, "currency": "ZMW", "next_step": "…", "next_step_date": "2026-12-08" },
  "override_reason": ""
}
```

`fields` takes the same keys as the edit and is saved in the same transaction, so
the screen can fill missing fields in place and move in one call. Moving to Won or
Lost sets `close_date` to today when it is empty and not required. Moving a closed
deal back to an open stage clears `close_date`, `loss_reason_id` and `loss_note`.

When the gate blocks the move, the answer is **422**:

```json
{
  "status": 1,
  "message": "Proposal needs: Value, Next step and date.",
  "data": {
    "code": "GATE_BLOCKED",
    "stage": { "id": "…", "name": "Proposal" },
    "missing": [ { "field": "value", "label": "Value" }, { "field": "next_step", "label": "Next step and date" } ],
    "can_override": false
  }
}
```

With `override_reason` (at least 10 characters) and `deals.override_gate`, the move
goes through and is recorded with the reason and the missing fields, and audited.
Without the permission the answer is 403. `loss_reason` on Lost cannot be overridden.

### Committee

`POST /deals/:id/contacts` `{ "contact_id": "…", "role": "CHAMPION", "is_main": false }`.
`PATCH /deals/:id/contacts/:contactId` `{ "role": "…", "is_main": true }`. Making
someone main unmarks the previous main contact. Removing or unmarking the main
contact is refused while the current stage requires `main_contact`.

### Timeline

`GET /deals/:id/timeline?page=1&page_size=20` answers the ProfileIQ timeline shape
(`{ items: InteractionDTO[], total, page, page_size }`). Entries come from notes
added on the deal, its events (created, stage changes, won, lost, contract linked)
and the capture it came from. The same entries appear on the company timeline for
people who may see the deal.

`POST /deals/:id/notes` `{ "kind": "NOTE" | "CALL" | "MEETING" | "EMAIL", "summary": "…", "occurred_at": "…", "contact_id": "…" }`.

### Configuration

- `POST /deals/stages` `{ "name": "Tender", "after_stage_id": "…", "required_fields": ["value"], "probability": 40 }`
- `PUT /deals/stages/order` `{ "stage_ids": [ ids of all open stages in the new order ] }`
- `PUT /deals/stages/:id` `{ "name"?, "required_fields"?, "probability"? }`
- `POST /deals/loss-reasons` `{ "label": "…" }`, `PUT /deals/loss-reasons/:id` `{ "label"?, "archived"? }`
- `POST /deals/rates` `{ "currency": "USD", "rate": 26.4, "effective_date": "2026-12-01" }` (1 USD = ZMW 26.40)

### Audit actions

`DEAL_CREATE`, `DEAL_UPDATE`, `DEAL_DELETE`, `DEAL_VIEW`, `DEAL_MOVE`,
`DEAL_GATE_OVERRIDE`, `DEAL_CONTACT_ADD`, `DEAL_CONTACT_UPDATE`,
`DEAL_CONTACT_REMOVE`, `DEAL_NOTE_ADD`, `DEAL_STAGE_ADD`, `DEAL_STAGE_UPDATE`,
`DEAL_STAGE_ORDER`, `DEAL_STAGE_REMOVE`, `DEAL_LOSS_REASON_ADD`,
`DEAL_LOSS_REASON_UPDATE`, `DEAL_RATE_SET`, `DEAL_RATE_REMOVE`. Resource `deals`.

## Signals for ValueIQ

When a deal enters Won, two `lead_signals` rows are written in the same
transaction, and kept in step while the deal stays Won (an edit of the value or
close date updates them; leaving Won removes them):

| Field | `item_id` | `field` | `value` | `category` |
|---|---|---|---|---|
| Won value | `won_value` | `deal_value` | `ZMW 1200000.00` (code, space, amount with two decimals) | `FINANCIAL` |
| Won date | `won_date` | `deal_won_date` | `2026-12-31` | `FINANCIAL` |

Common columns: `origin_kind = 'DEAL'`, `origin_id = deal id`,
`signal_type = 'DEAL_WON'`, `source_type = 'DEAL'`, `source_trust = 0.9` (a person
recorded the win; a signed contract term is 0.95), `trust_basis = 'USER_ENTERED'`,
`account_id` the company, `contact_id` the main contact, `lead_source` the deal
reference, `captured_at` the close date, `confirmed_at` and `confirmed_by` the move.
No value row is written when the deal was won without a value (a gate override).

**Tag agreement with ValueIQ:** `signal_type = DEAL_WON` with `category = FINANCIAL`
is the proposal. It is isolated in `modules/deals/signals.go` so it is a one-line
change if the ValueIQ owner prefers another tag.

## For other modules (Trajectory, FocusIQ, ForecastIQ, Ask 360IQ)

Over HTTP, use `GET /deals` and `GET /deals/summary` with the caller's token: scope
and masking apply automatically. Inside the backend, call the Go functions in
`modules/deals` with a `profiles.Actor`; they apply the same rules:

```go
deals.List(db, actor, deals.Filter{...}) (*deals.Page, error)
deals.Summary(db, actor, deals.Filter{...}) (*deals.SummaryView, error)
deals.Get(db, actor, id) (*deals.DealDetail, error)
deals.History(db, actor, id) ([]deals.HistoryItem, error)
```

Guidance:

- Use `stage.kind` (`OPEN`, `WON`, `LOST`) and `stage.position`, never stage names:
  organisations rename and add stages.
- ForecastIQ: `deal_stage_changes` holds the value and currency at each move, and
  `deal_stages.probability` gives a default weight per stage.
- FocusIQ and the Today list: `next_step_date`, `expected_close_date` and
  `days_in_stage` are indexed and filterable.
- Trajectory can create deals with `POST /deals` and `"source": "TRAJECTORY"`, and
  can mount the `CreateDealDialog` component from `frontend/src/components/deals`.
