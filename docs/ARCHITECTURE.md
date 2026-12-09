# Architecture

## The rule that shapes everything

| Part | Does | Never does |
|---|---|---|
| **The model (LLM)** | reads a document and returns structured fields; suggests that two descriptions mean the same thing | arithmetic; deciding a match; deciding a discrepancy exists |
| **Go** | validates the model's output; normalises names and units; scores matches; calculates every number; creates discrepancies | guess a missing value |
| **PostgreSQL** | stores documents, extracted values with their provenance, matches, discrepancies and their history | |
| **React** | shows the evidence and records the person's decisions | |
| **The person** | confirms classification, corrects values, confirms matches, decides what a discrepancy means | |

## Data flow

```mermaid
flowchart LR
  U[User uploads a PDF] --> S[Safe storage + SHA-256]
  S --> T[Text per page]
  T --> C[Model: classify]
  C --> E[Model: extract fields and line items]
  E --> V[Go: validate and normalise]
  V --> R[Person reviews and corrects]
  R --> M[Go: score matches between documents]
  M --> X[Person confirms matches]
  X --> Q[Go: reconcile quantities and prices]
  Q --> D[Discrepancies with evidence]
  D --> N[Person records status and note]
```

Each arrow is a stage that can fail on its own, and each stage's result is stored, so a failure
in extraction never loses the upload, and a person can fix a value without re-running the model.

## Reconciliation: how a number is produced

1. Only **verified** values are used. An unreviewed extraction is shown but never reconciled.
2. Documents are grouped into a *transaction* by confirmed matches.
3. Line items are aligned across the documents of a transaction (same material, compatible
   unit). An alignment the code is not sure of is a question for the person, not a guess.
4. For each aligned item the code sums ordered, dispatched, received and invoiced quantities
   across all the documents in the group (so several deliveries and several receiving reports
   are handled), then compares them.
5. A shortfall is only called a shortage when the group has no scheduled later delivery.
   Otherwise the remainder is shown as *outstanding*. If the schedule is unknown, the result
   is *unable to determine*.
6. Quantities and amounts are `NUMERIC` in the database and exact fractions (`math/big.Rat`,
   from the standard library) in Go, parsed from text. **Never floating point**: in
   `float64`, 0.1 + 0.2 is not 0.3, and a reconciliation tool that rounds wrongly is worse
   than none.
7. Every discrepancy stores the documents, fields, pages and text that produced it.

Discrepancies carry a *fingerprint*, so re-running reconciliation updates an existing
discrepancy instead of creating a duplicate, and never overwrites a person's status.

## Matching

Signals, each with a weight and a stated reason: an explicit PO reference; project; supplier
(after normalising "Ltd", "Limited" and punctuation); overlapping materials (by normalised
description, specification and unit); dates in a plausible order; quantities that fit.
The result is one of **strong**, **possible**, **weak** or **conflicting**, with the reasons
listed in plain words. Nothing is merged without a person's confirmation unless the match
is strong and has no conflict, and even then it can be undone.

## Repository layout

```
siteledger/
  README.md
  .env.example            names of variables only, never values
  docs/                   MVP, architecture, database, plan
  backend/                Go
    cmd/server/           main.go: starts the server
    internal/
      config/             reads environment variables
      httpapi/            routes, handlers, JSON helpers
      store/              database access (SQL)
      storage/            file storage behind a small interface
      documents/          upload rules, hashing, page text
      llm/                the model client and its prompts and schemas
      extract/            validation and normalisation of model output
      match/              match scoring
      reconcile/          quantities, prices, discrepancies
      agent/              the Investigator: read-only tools, labelled facts, the loop, the checks on its report
    migrations/           numbered .sql files
  frontend/               React + TypeScript + Vite
    src/{pages,components,api,types,lib}/
  samples/                synthetic documents and how they were made
```

Packages under `internal/` cannot be imported from outside the module, which keeps the
boundaries honest.

## Choices, and why

- **Go standard library first.** Go 1.22 and later route by method and path
  (`GET /api/projects/{id}`) in `net/http`, so no router package is needed. The one early
  dependency is a PostgreSQL driver, `pgx`, because writing one is not a good use of days.
- **Plain SQL migrations**, applied by a short runner we write. Fewer moving parts, and
  clearer to explain.
- **No login in the MVP.** See `MVP.md`.
- **PDF text first.** A text PDF is read with `pdftotext` (poppler) or a Go library, chosen
  at the extraction stage. Scanned documents need OCR and come only if time allows.
- **No frontend UI kit.** Hand-written CSS with design tokens. Only React Router is added.
- **Files** are stored under a random name, never the uploaded name, in a directory outside
  the web root, behind an interface so cloud storage can replace it later.
- **Secrets** live in environment variables. `.env` is ignored by Git.

## Failure handling

Malformed PDF, empty text, model timeout, invalid model output, duplicate upload and database
error each produce a stored status and a plain-language message, never a crash and never a
silent success. Model output that fails validation is kept, marked as failed, and shown to
the person so they can enter the values by hand.
