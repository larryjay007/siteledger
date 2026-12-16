# SiteLedger

**Four documents. One purchase. Every difference found, with the evidence beside it.**

[![CI](https://github.com/larryjay007/siteledger/actions/workflows/ci.yml/badge.svg)](https://github.com/larryjay007/siteledger/actions/workflows/ci.yml)

![The SiteLedger landing page: four documents, one comparison, "8 lengths need review"](docs/images/landing.png)

SiteLedger helps small and medium general building contractors in Nigeria answer one question
about each purchase: *what was ordered, what was dispatched, what arrived, and what was charged?*
It reads the purchase order, dispatch note, receiving report and invoice, groups the ones that
belong together, compares them with exact arithmetic, and shows every difference next to the page
and the words it came from. On any finding, a bounded, read-only AI agent (the **Investigator**) can
look through the records and write a report in which every figure and quotation has been checked
against the documents by the program.

| | |
|---|---|
| **Live demo** | https://siteledger-black.vercel.app |
| **API** | https://siteledger-1.onrender.com (`/api/health`) |
| **Track** | AI & Agents, Zura Hack: Beta Edition (7 to 20 December 2026) |
| **Built** | Solo. All code in this repository was written during the hackathon. |
| **Data** | Every demo document is synthetic and says so on each page. |

## Contents

- [The problem](#the-problem)
- [See it in two minutes](#see-it-in-two-minutes)
- [How it works, step by step](#how-it-works-step-by-step)
- [The five demo scenarios](#the-five-demo-scenarios)
- [The Investigator (the agent)](#the-investigator-the-agent)
- [The rules it keeps](#the-rules-it-keeps)
- [Architecture](#architecture)
- [What it checks for](#what-it-checks-for)
- [API reference](#api-reference)
- [Configuration](#configuration)
- [Run it locally](#run-it-locally)
- [Deploy it](#deploy-it)
- [Testing](#testing)
- [Security](#security)
- [Limits you should know about](#limits-you-should-know-about)
- [More documentation](#more-documentation) and [Licence](#licence)

## The problem

On a building site the same purchase leaves four paper trails: the order the office placed, the
note the driver carried, the report the store keeper signed, and the invoice that arrives weeks
later. When the invoice says 100 lengths of reinforcement bar and the store keeper counted 92, the
difference is only found if someone lines the four documents up by hand. Most of the time nobody
does, and the cost is absorbed.

A tool for this has to be trusted by people who are about to ask a supplier, or a colleague, a
difficult question. So SiteLedger is built around three promises: **it never accuses anyone** (a
difference is "needs review", a question for a person), **it never guesses a missing figure**, and
**every number can be traced to the page and the words it came from**.

## See it in two minutes

1. Open **https://siteledger-black.vercel.app**. Under *Try it yourself*, change "Received" from 100
   to 92: the real reconciliation engine reports a difference of 8 lengths and shows the lines it
   came from. Choose "Delivery in two parts": 40 still to come is explained as *not a shortage*.
2. Press **Open the live demo**, then open the demo project. It holds five synthetic purchases and is
   read-only, so everyone sees the same thing.
3. In **At a glance**, follow *Go to the first one* to the 8-length difference on purchase
   PO/LKP2/0143. Open **Where this comes from** to see the two pages it rests on.
4. Beneath it, the **Investigator** panel holds a stored investigation: the steps the agent took and a
   report whose every statement links to a document, a page and a quotation.
5. Press **Make my own copy** to get an editable copy (it uses no reading quota) where you can correct a
   value, confirm a document, record a decision and run your own investigation.

## How it works, step by step

SiteLedger follows one purchase from paper to decision. The figures below are the demo's scenario B:
**100 ordered, 100 dispatched, 92 received, 100 invoiced.**

```mermaid
flowchart LR
  U[PDF or photo upload] --> S[Storage + SHA-256]
  S --> T[Text per page]
  T --> M[Model: classify and extract]
  M --> V[Go: validate and normalise]
  V --> P[Person reviews and confirms]
  P --> G[Go: group into purchases]
  G --> R[Go: exact reconciliation]
  R --> D[Findings with evidence]
  D --> N[Person records a decision]
  D --> I[Investigator agent, on request]
```

### 1. Upload

A file is accepted by its content, not its name: a PDF (up to 20 MB) or a JPEG or PNG photo of one
page (up to 10 MB). It is stored under a random name (never the uploaded name) and fingerprinted with
SHA-256. An identical file uploaded twice is kept, flagged and counted once.

- **A PDF:** text is read from each page with `pdftotext`. A scan without a text layer is not read;
  the app says so and asks for a photo of each page instead.
- **A photo:** on a building site the receiving report is often a book and a biro, so a photo of the
  page is accepted. The model writes the page out as plain text, keeping crossed-out figures
  (`~~95~~ 92`) and marking anything unreadable `[?]` rather than guessing. That text then goes
  through exactly the same reading and checks as a PDF's. The review page shows the photo beside the
  values with a reminder to check every figure against it, because here the model also did the
  transcription.

### 2. Read (the model proposes, Go decides)

A background worker sends each document, one at a time with a pause between them to respect the
model's free-tier rate limit, to a Gemini model with a structured-output schema. It classifies the
document (purchase order, delivery or dispatch note, receiving report, invoice) and extracts its
header fields and its rows.

Nothing the model says is stored unless it can be found in the document:

- every value must come with a quotation, and the quotation must appear on the page the model names;
- the value must appear inside its quotation;
- numbers and dates are parsed by the program into exact values, never taken from the model's own
  arithmetic.

What fails a check is dropped and reported as a warning in plain words ("we could not confirm
this"), so a person sees a gap rather than a wrong value.

### 3. Check and confirm

![The review page: the text read from the document with the source of a value highlighted, beside the extracted details](docs/images/review-page.png)

A person reviews each document beside the original PDF or photo (or the text that was read), with **Show on
page** highlighting where each value came from. They correct anything wrong (the model's original
reading is kept beside the correction) and confirm. **Only confirmed documents are compared.**

### 4. Group into purchases

![A purchase grouped from four documents, each with the reason it was linked](docs/images/purchase-grouping.png)

Documents are grouped into purchases by the numbers printed on them: the order number quoted on a
delivery note, the delivery note quoted on a receiving report, and so on. Every link comes with its
reasons in plain words. **Nothing is merged on a guess:** when a document quotes no order number,
the program suggests a match from other evidence (supplier, project, materials, dates) and asks a
person to confirm it. A document that contradicts the rest of its purchase is held out of the
figures, with the reason, and nothing about it is discarded.

### 5. Reconcile

Ordered, dispatched, received and invoiced quantities are added up per material, across every
document in the purchase, with exact decimal arithmetic in Go (`math/big.Rat`). Rows written
differently by each party ("12mm reinforcement bar (Y12), 12m lengths", "12mm rebar, 12m", "Y12
bars, 12m") are recognised as one material by fixed spelling and specification rules, and the row
shows which wordings were joined and where each came from. A total that no document gives is
shown as a dash, never as 0.

### 6. Review the findings

![A finding: 92 against 100, a difference of 8 lengths, worth 76,000.00 at the invoice's own price, with the two source pages quoted](docs/images/finding-evidence.png)

Each difference appears with a priority, the two figures that disagree, and the source text of
each, with the matched number highlighted. When a quantity was billed but not recorded as received,
the finding also says what it comes to at the invoice's own printed unit price (8 lengths x
9,500.00 = 76,000.00), worked out exactly in Go. That amount is before tax and discounts, is shown
only when the invoices print one single price for the material, and is a reason to look, not a
claim that money is owed.

A person then records what they decided: *needs review*, *under investigation*, *explained*,
*resolved* or *unable to determine*, with a note. Decisions and history are kept. Findings carry a
stable fingerprint, so a person's notes survive when the documents change, and a finding that is
no longer found says so instead of disappearing.

### 7. See where you stand

![The project dashboard: documents confirmed, purchases complete, findings needing attention, open amount](docs/images/project-glance.png)

The project page opens on **At a glance**: how many documents are confirmed, how many purchases are
complete, what needs attention (by priority), the open amount, balances still to be delivered, and
what has been decided. Every count is computed when asked for; nothing is cached, so nothing can
drift.

### 8. Try the engine without an account

![The "Try it yourself" panel: edit the four totals and watch the engine's verdict](docs/images/playground.png)

The landing page calls the real reconciliation engine (nothing is saved) so anyone can see the
rules at work: a normal purchase, a shortage, a delivery in two parts, an invoice not yet received.

## The five demo scenarios

The 22 synthetic PDFs in [`samples/`](samples/) cover five situations. The shared demo project holds
all five, already read and confirmed. They are generated by [`samples/generate.mjs`](samples/generate.mjs)
from the data in [`samples/scenarios.mjs`](samples/scenarios.mjs).

| | Scenario | What the documents say | What SiteLedger concludes |
|---|---|---|---|
| **A** | Normal purchase | 100 ordered, dispatched, received and invoiced. The supplier's name is written four ways. | Nothing to review. |
| **B** | Quantity difference | 100 ordered, dispatched and invoiced; the site counted **92**. | High priority: 8 lengths between received and invoiced, 76,000.00 at the invoice's price. Needs review, not an accusation. |
| **C** | Partial delivery | 100 ordered, 60 delivered, the other 40 promised for 18 Dec 2026 in the delivery note's remarks. | **Not a shortage:** 40 still to be delivered, with the promise quoted. After the promised date it reads "needs review: find out whether it arrived". |
| **D** | Missing order reference | The invoice names neither the order nor the delivery note. | Suggests the match from other evidence and asks a person to confirm it. |
| **E** | Duplicate invoice | The same invoice arrives again, as an identical copy and as a re-saved copy. | Counted once, flagged as a possible duplicate (medium priority). If copies disagree, they are not counted at all until a person checks. |

## The Investigator (the agent)

A finding says *what* disagrees. The Investigator helps a person see what the records can and
cannot say about *why*, without ever deciding it.

![The Investigator on finding B: the four totals, the steps it took, and its checked statements](docs/images/investigator-1.png)
![The rest of the report: what is unexplained, what to check next, the program's own money figure](docs/images/investigator-2.png)

It is **one agent, bounded and read-only**, working on one finding at a time. It is not an
open-ended autonomous system: it cannot change a value, a status or a note, and it cannot act
outside the finding it was started on.

```mermaid
flowchart TB
  F[Finding + its purchase] --> L
  subgraph L[Loop: at most 6 model calls, 60 seconds]
    direction LR
    A[Model chooses up to 3 read-only tools] --> T[Go runs them and returns labelled facts F1, F2, ...]
    T --> A
  end
  L --> R[Model writes a report: statements citing facts, figures as placeholders like F5]
  R --> C[Go checks every statement]
  C -->|passes| OK[Shown with its sources]
  C -->|fails| X[Removed, counted, reason shown]
  X -.->|one correction turn| R
```

### The six tools

All read-only, and all scoped in Go to the one project (a document id from another project is refused):

| Tool | Returns |
|---|---|
| `get_finding` | the finding, its figures and the money at stake |
| `get_purchase` | the purchase's documents (with ids), the four totals per material, what is still due, documents held out |
| `get_document` | one document's confirmed values and rows, each with page and quotation (a document nobody has confirmed returns no values) |
| `read_page` | the text of one page |
| `search_documents` | where a word or reference appears on any page of the project |
| `get_history` | notes and decisions people recorded, and earlier AI investigations (never evidence) |

### Facts, not numbers

Every tool result is turned into **labelled facts** (`F1`, `F2`, ...). A fact is an exact value with its
document, page and quotation, or a statement from the program, for example *"The program searched all
22 pages of the project's 22 documents for 'damaged': no page matches."* The model never writes a
figure itself. In its report it writes `{F5}`, and **Go substitutes the exact value** (so "a difference
of {F5}" becomes "a difference of 8 lengths").

### What the program checks

Each statement the model writes is classified as *established fact*, *unresolved question*,
*evidence gap* or *suggested action*, and is removed (and counted on the page, with its reason) if:

- it writes a figure itself, or a number in words, instead of citing a fact that holds it;
- it cites a fact that no tool returned;
- it quotes words that are not on a page of a document it cites;
- an established fact rests on an earlier AI report, on a quotation that could not be verified, or on
  nothing at all;
- an established fact states a cause (*because*, *due to*, *led to* ...): the records can show what a
  document says, never why;
- anything accuses a person (theft, fraud, dishonesty ...), even to deny it;
- an *evidence gap* ("the records do not contain ...") does not cite a fact that itself shows an
  absence, such as a search with no match.

The model gets **one correction turn** to fix removed statements. The "money at stake" is the
program's own figure (quantity difference x the invoice's printed unit price); the model does not choose
it.

### Honest by construction

- An investigation records the **confirmed data** it looked at. If a document is later corrected, the
  investigation is marked **Out of date** rather than silently trusted. A person's status change or
  note does not make it out of date.
- The run is saved step by step in the background; the page polls and shows the steps as they really
  happen. If the server restarts mid-run, the investigation is marked *interrupted*, never left running.
- If the agent reaches its limit before it can write a report, the page says why instead of showing
  nothing.
- **Free-tier protection:** one investigation runs at a time on the whole site, and the site-wide cap
  is `INVESTIGATOR_DAILY_CALLS` model calls per 24 hours (default 10; `0` switches the Investigator
  off). The shared demo shows its stored investigation; **Make my own copy** lets you run one.

Design details are in [`docs/AGENT_PLAN.md`](docs/AGENT_PLAN.md).

## The rules it keeps

| Rule | How it is enforced |
|---|---|
| The model never does arithmetic | All totals use exact decimal fractions (`math/big.Rat`) in Go. Quantities travel as decimal text, never floating point. In an investigation, every figure is a placeholder that Go fills in. |
| The model is never the sole authority | It reads documents and, in the Investigator, reads records. Matching, grouping and every finding come from deterministic Go code that a person can inspect, and a person decides. |
| A missing value stays missing | A total that is on no document is shown as a dash, never as 0. Nothing is invented. |
| A difference is "needs review" | The wording never accuses anyone. Findings are questions for a person; accusatory wording is refused in the Investigator's reports. |
| Every value is traceable | Page number and source text are stored with each value and shown with each finding. |
| Corrections keep the original | The model's reading is stored beside the person's correction. |
| Demo data is synthetic | The samples in [`samples/`](samples/) are generated, and every page is marked SYNTHETIC. |

## Architecture

| Part | Technology |
|---|---|
| Backend | Go 1.25, standard-library HTTP router, pgx v5 |
| Frontend | React 19, TypeScript, Vite (no UI framework; hand-written CSS) |
| Database | PostgreSQL (Supabase in production) |
| Files | Supabase Storage in production, local disk in development, behind one small interface |
| Model | Google Gemini with structured JSON output |
| Hosting | Vercel (front end), Render (API), Supabase (database and files) |

Who does what:

| Part | Does | Never does |
|---|---|---|
| **The model** | reads a document and returns structured fields; in the Investigator, chooses which read-only tool to use next and drafts statements | arithmetic; deciding a match; deciding a finding exists; writing a figure |
| **Go** | validates the model's output; normalises names and units; scores matches; calculates every number; creates findings; checks every Investigator statement | guess a missing value |
| **PostgreSQL** | stores documents, values with their provenance, matches, findings, their history and investigations | |
| **React** | shows the evidence and records the person's decisions | |
| **The person** | corrects values, confirms documents and matches, decides what a finding means | |

Purchases and findings are **derived** from the confirmed documents every time they are read, not
stored as separate figures that could drift. Decisions are stored against a stable fingerprint.

### Project structure

```
siteledger/
  backend/                    Go
    cmd/server/               the API (also serves the built web app in the Docker image)
    cmd/backup/               save and restore all data and PDFs
    cmd/copydata/             copy a local database into a hosted one
    cmd/supacheck/            check a Supabase connection
    internal/
      httpapi/                routes, handlers, rate limits, the read-only guard, investigations API
      store/                  all SQL; migrations/ holds numbered .sql files
      storage/                file storage (local disk or Supabase) behind one interface
      pdftext/                text out of PDFs, page by page
      llm/                    the Gemini client and its prompts and schemas
      extract/                validation and normalisation of what the model read
      pipeline/               the background worker that reads documents one at a time
      match/                  match scoring and the reasons for it
      reconcile/              totals, material alignment, findings, money at stake
      agent/                  the Investigator: tools, facts, loop, report checks
      config/                 environment settings
  frontend/src/               React: pages/, components/, api/, lib/, types/
  samples/                    the 22 synthetic PDFs and the scripts that generate them
  scripts/                    dev-db.ps1 (local database), smoke-live.ps1 (checks a deployment)
  docs/                       architecture, database, deployment, backup, plan, agent design
  .github/workflows/          CI, and a keep-awake ping for the free hosting
  Dockerfile                  one image: the Go server, pdftotext and the built web app
```

### Data model

Tables: `projects`, `documents`, `document_pages`, `extractions` (every model run, immutable),
`document_fields`, `line_items`, `match_decisions`, `discrepancies` (findings),
`discrepancy_events` (append-only history) and `investigations`. Row-level security is on for every
table. See [`docs/DATABASE.md`](docs/DATABASE.md).

## What it checks for

- **Quantity differences:** invoiced against received (high priority), received against dispatched,
  and received against ordered. The finding says what it comes to at the invoice's own unit price when
  that is clear.
- **Unit price differences** between the order and the invoice.
- **A row's own arithmetic:** quantity x unit price against the line total printed on the same row.
- **A missing document** in a purchase.
- **Duplicate invoices:** copies that agree are counted once and flagged; **copies that disagree**
  (same invoice number, different contents) are *not* counted at all until a person checks, and the
  finding says what differs.
- **Materials kept apart:** two rows that read alike but state different specifications (a different
  size or grade) are different materials. A specification stated on one document and not confirmed by
  another is raised as a question, never merged on a guess.
- **Documents held out, not guessed:** a document that contradicts the rest of its purchase is held out
  of the figures, with the reason. An invoice that covers several orders carries the order on each
  row; until a person fills those in, it is held out rather than placed on one order.
- **A promised delivery:** a balance promised for a later date is "still to be delivered", shown with
  the document, page and words that promise it. Once that day has passed it reads "needs review: find
  out whether it arrived". It is never called a shortage.

## API reference

JSON over HTTP. Ids are UUIDs. There is no sign-in. Writes to the shared demo answer `403`.

| Method and path | What it does |
|---|---|
| `GET /api/health` | Server and database status |
| `GET /api/playground/reconcile?ordered=100&dispatched=100&received=92&invoiced=100` | Runs the real engine on typed totals, with an optional `scheduled=YYYY-MM-DD`; a total left out means "no such document", never 0 (nothing saved) |
| `POST /api/projects` | Create a project |
| `GET /api/projects`, `GET /api/projects/{id}` | List projects, get one |
| `POST /api/projects/{id}/copy` | Make an editable copy of a project (no model calls) |
| `POST /api/projects/{id}/documents` | Upload a PDF or a JPEG/PNG photo of a page (type, size, rate checked) |
| `GET /api/projects/{id}/documents` | List documents and their status |
| `GET /api/projects/{id}/documents/{docId}` | One document with fields and rows |
| `GET .../documents/{docId}/file`, `.../pages`, `.../extraction` | The original file, its page text, the model run |
| `PUT .../documents/{docId}/fields/{name}` | Correct a header value (the original is kept) |
| `POST/PUT/DELETE .../documents/{docId}/line-items[/{itemId}]` | Add, correct or remove a row |
| `PUT .../documents/{docId}/type` | Correct the document's type |
| `POST .../documents/{docId}/verify` | Confirm a document |
| `POST .../documents/{docId}/extract` | Read (or re-read) a document with the model |
| `GET /api/projects/{id}/matches` | Proposed purchases, with the reasons for each link |
| `PUT/DELETE /api/projects/{id}/matches/decisions` | Confirm or undo a match |
| `GET /api/projects/{id}/reconciliation` | Totals per material and the findings, per purchase |
| `GET /api/projects/{id}/discrepancies`, `.../{discId}` | Findings and one finding's history |
| `PUT .../discrepancies/{discId}/status` | Record a decision |
| `POST .../discrepancies/{discId}/notes` | Add a note |
| `GET /api/projects/{id}/dashboard` | The "At a glance" figures |
| `GET .../discrepancies/{discId}/investigations` | A finding's investigations (marked out of date when stale) |
| `POST .../discrepancies/{discId}/investigations` | Start one: answers `202` at once and runs in the background |
| `GET /api/projects/{id}/investigations/{invId}` | One investigation, with the steps so far (the page polls this) |

Writes are limited per visitor (240 a minute). Expensive requests (uploading, copying a project,
reading a document again, starting an investigation) are limited to 16 an hour and 40 a day. Investigation answers: `501` when no model is configured,
`409` when another is running or the finding has changed, `429` at the daily cap.

## Configuration

Settings are environment variables. `backend/.env` is ignored by Git; [`backend/.env.example`](backend/.env.example)
lists the names without values.

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | Port the API listens on |
| `DATABASE_URL` | none (required) | PostgreSQL connection string (on Supabase use the *session pooler*, port 5432) |
| `DATABASE_URL_TEST` | none | A database whose name ends in `_test`, which the database tests wipe |
| `STORAGE_BACKEND` | `local` | `local` (folder below) or `supabase` (private bucket). Hosts with a temporary disk must use `supabase` |
| `STORAGE_DIR` | `storage` | Folder for uploaded files in local mode |
| `SUPABASE_URL`, `SUPABASE_BUCKET`, `SUPABASE_SERVICE_KEY` | bucket `siteledger-docs` | For `supabase` storage. The service key is secret: set it only in the host's settings |
| `ALLOWED_ORIGINS` | none | Addresses allowed to call the API from a browser, comma separated, no trailing slash. Never `*` |
| `STATIC_DIR` | none | Serve the built web app from the API (used by the Docker image) |
| `PDFTOTEXT_PATH` | `pdftotext` | The program that reads text out of PDFs (Xpdf or Poppler) |
| `GEMINI_API_KEY` | none | Enables reading and the Investigator. Without it you can still enter values by hand |
| `GEMINI_MODEL` | `gemini-3.1-flash-lite` | Which Gemini model to use |
| `INVESTIGATOR_DAILY_CALLS` | `10` | Site-wide cap on Investigator model calls per 24 hours; `0` turns it off |

## Run it locally

You need Go 1.25 or newer, Node 22 or newer, Git, PostgreSQL 16 and `pdftotext`
(Xpdf, which ships with Git for Windows, or Poppler: `apt install poppler-utils` /
`brew install poppler`). If the server cannot find `pdftotext` it says so when it starts; set
`PDFTOTEXT_PATH` to its full path.

### 1. The database

**Windows (the project's own private server).** This creates a PostgreSQL server inside the project
(in `.local/`, ignored by Git) on port 5433. It does not touch any PostgreSQL you already have, and
everything is generated:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\dev-db.ps1 setup
```

Run it in a normal PowerShell window and leave that window open. Later: `scripts\dev-db.ps1 start`,
`stop` and `status`. The script writes `backend/.env`. Add your own `GEMINI_API_KEY` (and optionally
`GEMINI_MODEL`) there to enable reading and the Investigator.

**macOS or Linux.** Use any PostgreSQL 16 you have, create a database, and copy
`backend/.env.example` to `backend/.env` with your `DATABASE_URL` (for example
`postgres://user:password@localhost:5432/siteledger`).

### 2. The API and the web app

```bash
# the API (http://localhost:8080). It creates its tables on start.
cd backend
go run ./cmd/server

# the web app (http://localhost:5173), in another terminal
cd frontend
npm install
npm run dev
```

Open http://localhost:5173. The footer says "Server connected" when the web app can reach the API
and the API can reach the database. In development the web app forwards `/api` to the API, so there
is nothing else to configure.

### 3. Try it with the sample documents

[`samples/`](samples/) holds the 22 synthetic PDFs. Create a project, upload a scenario's four
documents, and watch them be read. With a `GEMINI_API_KEY` set they are read by the model; without
one you can enter values by hand on the review page.

Tables are created by the numbered files in `backend/internal/store/migrations/`, applied once each
in order. To change the schema, add a new file; never edit one that has been applied.

## Deploy it

The free-tier setup (Vercel for the pages, Render for the API in Docker, Supabase for the database and
files) is described step by step in [`docs/DEPLOY.md`](docs/DEPLOY.md). After a deploy,
`scripts/smoke-live.ps1` checks the live site against the numbers it is supposed to show: 22 documents
confirmed, 5 purchases, the 8-length finding worth 76,000, the promised delivery, that the demo
refuses writes, and that the stored investigation is complete and current.

```powershell
powershell -ExecutionPolicy Bypass -File scripts\smoke-live.ps1
```

Saving and restoring all data and PDFs is covered in [`docs/BACKUP.md`](docs/BACKUP.md).

## Testing

```bash
cd backend && go vet ./... && go test ./...
cd frontend && npm run build && npm run lint
```

More than 400 automated Go test functions cover matching, reconciliation (including exact decimals
such as 0.3, partial deliveries, conflicting invoice copies and the "missing is not zero" rule), the
HTTP API (including that the read-only demo refuses every write), storage, migrations, the rate
limiter, and the Investigator (its tools, the checks on its report, and a whole investigation run
through the real database with a scripted model).

- **Mutation checks.** New tests are checked by deliberately breaking the code to confirm a test fails;
  a test that survives is rewritten until it catches the break.
- **Database tests** run when `DATABASE_URL_TEST` is set and wipe that database, so they refuse to run
  unless its name ends in `_test`.
- A test guarantees that row-level security is enabled on every table, and another that the backup tool
  lists every table a migration creates.
- **CI** runs on every push: vet, tests, front-end build and lint, and a Docker image build that is
  started beside a database.

## Security

- No secrets in Git (history scanned); keys live only in the hosting dashboards.
- Row-level security on every table, so the public Supabase key can read and write nothing. Stored
  PDFs are in a private bucket and served only through the API.
- CORS allows only the front end's exact address; security headers and a content security policy are
  set on both hosts.
- Uploads are checked by content to be real PDFs, JPEGs or PNGs, size-limited, and rate-limited per visitor.
- The shared demo is locked: every write route is wrapped by a guard (and a test scans the source to
  make sure no write route escapes it).
- The Investigator can only read, only inside one project, and its output is checked before anyone
  sees it.

## Limits you should know about

- **No sign-in.** Anyone with the address can use it. That suits a demo with synthetic data and is
  wrong for real records. Accounts and per-company data are the first thing a real deployment needs.
  The shared demo project is read-only; **Make my own copy** gives an editable copy in which you can
  correct, confirm and record decisions.
- **Free hosting.** The API sleeps when idle, so the first request after a quiet spell can take up to a
  minute (the page says so while it waits). The model's free tier allows about 20 requests a day per
  model, so reading many new documents in one day is limited. The demo project is already read.
- **Photos are one page each, read by the model.** A photo costs one extra model request (about 20 a
  day on the free tier). Handwriting can be misread, for example "Binding" as "Bending"; that is why a
  person confirms each figure against the photo. A PDF scan without text is not read; upload a photo
  of each page instead. HEIC photos (some iPhones) are refused; sending the photo through WhatsApp
  first turns it into a JPEG.
- **Scope.** It reconciles quantities, unit prices, a row's arithmetic, missing documents and
  duplicates. It does not do accounting, payments, inventory or supplier marketplaces.
- **Four kinds of document.** Purchase orders, delivery notes, receiving reports and invoices. Credit
  notes, returns and re-issued invoices are not modelled: an invoice re-issued under the same number
  with different contents is held for a person to check, not counted.
- **Money is shown, not accounted.** An amount appears only when the invoices print one clear unit
  price. It is in whatever currency the paper uses (no currency is read), before tax, and is a reason
  to look, not a claim that money is owed.
- **The Investigator can be wrong or find nothing.** Its checks remove statements that break the rules
  but cannot make a true statement out of an incomplete record; it may stop early (the page says why)
  and its answer is a set of questions for a person, never a verdict. It is limited by the free model
  quota.
- **A person confirms what the model read.** The model can misread a page, which is why nothing is
  compared until a person has checked it beside the original and confirmed it.

## More documentation

- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md): the design in more detail.
- [`docs/DATABASE.md`](docs/DATABASE.md): tables, columns and integrity rules.
- [`docs/AGENT_PLAN.md`](docs/AGENT_PLAN.md): the Investigator's design, limits and stages.
- [`docs/DEPLOY.md`](docs/DEPLOY.md): putting it online on free plans.
- [`docs/BACKUP.md`](docs/BACKUP.md): saving and restoring the data and PDFs.
- [`docs/MVP.md`](docs/MVP.md), [`docs/PLAN.md`](docs/PLAN.md): requirements and plan.
- [`samples/README.md`](samples/README.md): the synthetic documents.

## Licence

Apache License 2.0. See [LICENSE](LICENSE).
