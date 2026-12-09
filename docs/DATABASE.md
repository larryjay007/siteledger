# Database design (PostgreSQL)

Three ideas drive the design:

1. **Keep what the model said, and keep what the person decided, separately.** A correction
   never overwrites the original.
2. **Every value remembers where it came from**: document, page and the text it was read from.
3. **Counts on the dashboard are queries, not stored numbers.** Nothing is cached, so nothing
   can drift or be invented.

## Relationships

```mermaid
erDiagram
  projects ||--o{ documents : has
  projects ||--o{ match_decisions : "person's answers"
  documents ||--o{ match_decisions : about
  documents ||--o{ document_pages : "text per page"
  documents ||--o{ extractions : "model runs (immutable)"
  documents ||--o{ document_fields : "header values"
  documents ||--o{ line_items : "material rows"
  documents }o--o| documents : "duplicate_of"
  projects ||--o{ discrepancies : "findings (purchases are derived, not stored)"
  discrepancies ||--o{ discrepancy_events : "history (append-only)"
  discrepancies ||--o{ investigations : "agent runs (AI output, kept apart)"
```

## Tables

**`projects`**: `id` (uuid), `name` (required), `description`, `read_only`, `created_at`, `updated_at`. A read-only project (the shared demo) can be read and copied through the API, never changed: every route that writes refuses it with 403. Migration 0009 locks the demo by its name once; a project created afterwards is never read-only. `POST /api/projects/{id}/copy` turns the demo into an ordinary project in one transaction (documents, page text, model runs, values and rows with the model's original reading beside each correction, and match decisions; not the findings, which are derived). The copy gets its own file names, because a stored file name is unique.

**`documents`**: one row per upload. `project_id` (FK, cascade), `original_filename` (for
display only), `stored_name` (random, unique: the only name used on disk), `sha256`,
`size_bytes`, `mime_type`, `page_count`, `doc_type`, `doc_type_confidence`,
`doc_type_source` (`ai` or `user`), `status`, `status_message`, `duplicate_of` (FK to another
document, null normally), `uploaded_at`. The hash is **not** unique: a second upload of the same
file is stored and flagged as a duplicate, so the person sees what happened.

**`document_pages`**: `(document_id, page_number)` primary key, `text`. Gives every value a place to point to.

**`extractions`**: one row per model run, never edited. `provider`, `model`,
`prompt_version`, `status` (`ok`, `invalid`, `failed`), `raw_response` (jsonb), `error`.
Lets us re-run, compare, and explain what the model actually returned.

**`document_fields`**: header values (reference, supplier, date, PO reference, project,
delivery date, remarks, totals). `(document_id, field_name)` unique. `value` (current),
`original_value` (what the model returned, null if entered by hand), `source`
(`ai`, `user_corrected`, `manual`), `verified`, `source_page`, `source_excerpt`.
`field_name` is restricted by a CHECK to the known list.

**`line_items`**: material rows. `(document_id, line_number)` unique. `description`,
`specification`, `quantity`, `unit`, `unit_price`, `total`, `currency` (default `NGN`),
plus the same provenance columns as above and `original` (jsonb of the model's row).
Quantities and money are `NUMERIC(18,4)`. Missing is NULL, never 0.
`po_reference` (migration 0008, empty by default) is the purchase order a row itself names. An invoice
that covers several orders carries one on each row; the header holds only one.

**Decision (Stage 6): transactions are derived, not stored.** The first design stored
`transactions` and `transaction_documents`. Building the matcher showed that was the wrong
shape: a group is a pure function of the documents' printed references, so storing it only
creates something that can go stale. When a person corrects a purchase-order number, the
documents regroup by themselves; a stored group would have to be repaired. So `internal/match`
works the groups out again on every request, and the database keeps only what a person
decided:

**`match_decisions`** (migration 0005): `project_id`, `document_id`, `transaction_key` (the
purchase as the matcher names it, for example `po:POLKP20145`), `decision` (`confirmed` or
`rejected`), `decided_at`. `UNIQUE (document_id, transaction_key)`, and a partial unique
index allows at most one `confirmed` row per document, so a document sits in one purchase.
`rejected` is remembered so the pair is not suggested again. If the references change so a
key no longer exists, its decisions stop applying and nothing is left behind.

Consequence for later stages: a discrepancy identifies its purchase by this key, not by a
foreign key to a stored group.

**One invoice covering several orders: no many-to-many table.** A document is still placed by what it
prints, and a document naming several purchase orders is not placed whole anywhere. The matcher splits
it by the order each *row* names (`line_items.po_reference`): each purchase counts only its own rows.
If any row cannot be assigned (it names no order, or one that is not in the project) the whole document
is held out of every purchase it names, with the reason, until a person fills in the rows' orders on the
review page. Nothing is guessed from quantities or materials, and a list of orders is never turned into a
purchase of its own. The allocation is the row field itself, so it keeps the model's original and the
source text like every other value.

**Decision (Stage 8): findings are recomputed, a person's decisions are stored.** Same
reasoning as the purchases: what the reconciler finds is a function of the confirmed
documents, so it is worked out again on every request. A row in `discrepancies` exists so a
person's status and notes have something to attach to, and so the evidence is kept as it was
last seen.

**`discrepancies`** (migration 0006): `project_id`, `transaction_key` and `transaction_label`
(the purchase, as the matcher names it), `kind`, `priority` (`low`, `medium`, `high`),
`status` (default `needs_review`; `under_investigation`, `explained`, `resolved`,
`unable_to_determine`), `summary`, `material`, `unit`, `expected`, `actual`, `difference`
(NUMERIC, null when a finding has no figures, never zero), `evidence` (jsonb: document, line
item, page, quoted text, field, value), `active`, `detected_at`, `last_seen_at`, `updated_at`.
**`UNIQUE (project_id, fingerprint)`** makes re-running reconciliation safe. Re-running:

- a new finding is inserted as `needs_review`;
- a known one has its facts refreshed and its **status left alone**;
- one that is no longer produced is kept and marked `active = false` (a correction can make
  a finding go away; the notes and history must not);
- one that comes back becomes active again with its old status.

Kinds: `quantity_mismatch`, `price_mismatch`, `amount_mismatch`, `missing_document`,
`possible_duplicate`, `conflicting_reference` (the CHECK lists all six; the reconciler
currently produces the first, second, fourth and fifth).

**`discrepancy_events`**: append-only history: `event_type` (`detected`, `status_changed`,
`note`, `data_changed`, `no_longer_found`, `found_again`), `from_status`, `to_status`,
`note`, `created_at`. The current status lives on the discrepancy; the history lives here.
When the figures change, the old summary is written into the event, so what was once shown
is never lost.

There is no separate evidence table and no `activity` table. The evidence is a snapshot on
the discrepancy, and the dashboard's "recent activity" is a query over `discrepancy_events`.
There is no `item_links` table either: alignment of rows across documents is computed by the
reconciler.

**`investigations`** (migration 0010): what the Investigator agent did about one finding. `project_id`,
`discrepancy_id`, `status` (`running`, `completed`, `stopped_early`, `failed`, `interrupted`),
`data_signature` (a SHA-256 of the confirmed data it looked at, so a later correction shows it as out of
date), `prompt_version`, `model`, `calls_used`, `steps`, `facts` and `report` (JSON written by the
program), `reason`, timestamps. It is AI output kept apart from a person's notes and decisions, and it
never changes a finding's status. A partial unique index allows only one `running` row in the whole
table, because the free model quota is shared. A project copy does not copy investigations.

**`schema_migrations`**: `version`, `applied_at`.

## Integrity rules

- Foreign keys everywhere; project deletion cascades to its documents and everything under them.
- `CHECK` constraints on every status and kind column, so an invalid value cannot be stored.
- Confirmed state is not a boolean: `suggested`, `confirmed` and `rejected` are three states,
  so a rejected match is remembered and not suggested again.
- Money and quantity: `NUMERIC`, read into `math/big.Rat` in Go. No floating point.
- Indexes on `documents(project_id)`, `documents(sha256)`,
  `discrepancies(project_id, status)`, `discrepancy_events(discrepancy_id, created_at)`.

## Not in the MVP

Users and permissions, soft deletes, versioned re-extraction history beyond `extractions`,
multi-currency conversion.
