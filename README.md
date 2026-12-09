# SiteLedger

**Four documents. One purchase. Every difference found, with the evidence beside it.**

SiteLedger helps small and medium general building contractors in Nigeria answer one question
about each purchase: *what was ordered, what was dispatched, what arrived, and what was charged?*
It reads the purchase order, dispatch note, receiving report and invoice, groups the ones that
belong together, compares them with exact arithmetic, and shows every difference next to the page
and the words it came from.

**Live demo:** https://siteledger-black.vercel.app
(open the demo project, or change the numbers in "Try it yourself" on the front page)

Built solo for Zura Hack: Beta Edition (7 to 20 December 2026). All code in this repository was
written during the hackathon. All demo documents are synthetic and labelled as such.

## The problem

On a building site the same purchase leaves four paper trails: the order the office placed, the
note the driver carried, the report the store keeper signed, and the invoice that arrives weeks
later. When the invoice says 100 lengths of reinforcement bar and the store keeper counted 92, the
difference is only found if someone lines the four documents up by hand. Most of the time nobody
does, and the cost is absorbed.

## What it does

1. **Upload** the PDFs of a purchase. Each is stored, fingerprinted (SHA-256) and its text read page
   by page. An identical file uploaded twice is kept, flagged and counted once.
2. **Read.** A language model classifies each document and extracts its fields and line items. Every
   value keeps the page and the exact text it was read from.
3. **Check and confirm.** A person reviews each value beside the original PDF, corrects anything
   wrong (the original reading is kept) and confirms. Only confirmed documents are compared.
4. **Group.** Documents are grouped into purchases by the numbers printed on them. When a document
   quotes no order number the program asks; it never merges on a guess.
5. **Reconcile.** Ordered, dispatched, received and invoiced totals are added up per material.
6. **Review.** Differences appear with priority, the figures that disagree, and the source text of
   each. A person records what they decided (explained, resolved, under investigation, unable to
   determine) and a note. Decisions and history are kept.

A partial delivery is not a shortage: if 60 of 100 have arrived and the rest is promised for a date,
that is reported as "still to be delivered", not as a problem.

## The rules it keeps

| Rule | How it is enforced |
|---|---|
| The model never does arithmetic | All totals use exact decimal fractions (`math/big.Rat`) in Go. Quantities travel as decimal text, never floating point. |
| The model is never the sole authority | It only reads. Matching, grouping and every finding come from deterministic Go code that a person can inspect. |
| A missing value stays missing | A total that is on no document is shown as a dash, never as 0. Nothing is invented. |
| A difference is "needs review" | The wording never accuses anyone. Findings are questions for a person. |
| Every value is traceable | Page number and source text are stored with each value and shown with each finding. |
| Corrections keep the original | The model's reading is stored beside the person's correction. |
| Demo data is synthetic | The samples in [`samples/`](samples/) are generated, and every page is marked SYNTHETIC. |

## Try it in 30 seconds

Open the live site and scroll to **Try it yourself**. Change "Received" from 100 to 92 and the engine
reports a difference of 8 lengths. Choose "Delivery in two parts" and it explains that the 40 still
due is not a shortage. That panel calls the real reconciliation engine (nothing is saved).

The demo project holds five synthetic purchases that cover: a normal transaction, a quantity
discrepancy (100 ordered, 100 dispatched, 92 received, 100 invoiced), a partial delivery, a document
with a missing order reference, and an invoice that arrived three times.

## How it is built

```mermaid
flowchart LR
  U[PDF upload] --> S[Storage + SHA-256]
  S --> T[Text per page]
  T --> M[Model: classify and extract]
  M --> V[Go: validate and normalise]
  V --> P[Person reviews and confirms]
  P --> G[Go: group into purchases]
  G --> R[Go: exact reconciliation]
  R --> D[Findings with evidence]
  D --> N[Person records a decision]
```

| Part | Technology |
|---|---|
| Backend | Go 1.25, standard library HTTP router, pgx v5 |
| Frontend | React 19, TypeScript, Vite (no UI framework) |
| Database | PostgreSQL (Supabase in production) |
| Files | Supabase Storage in production, local disk in development, behind one small interface |
| Model | Google Gemini with structured JSON output |
| Hosting | Vercel (front end), Render (API), Supabase (database and files) |

Purchases and findings are **derived** from the confirmed documents every time they are read, not
stored as separate figures that could drift. Discrepancy decisions are stored against a stable
fingerprint, so a person's notes survive when the documents change. More detail is in
[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) and [`docs/DATABASE.md`](docs/DATABASE.md).

### Checks it can raise

Quantity mismatches (invoiced against received, among others), unit price differences between order
and invoice, a missing document in a purchase, and possible duplicate invoices.

### Tested

About 180 automated Go tests cover matching, reconciliation (including exact decimals such as 0.3,
partial deliveries and the "missing is not zero" rule), the HTTP API, storage, migrations and the
rate limiter. Several were checked by mutation: the code was deliberately broken to confirm a test
fails. A test also guarantees that row-level security is enabled on every database table. CI runs on
every push, including building the Docker image and starting it beside a database.

### Security

- No secrets in Git (history scanned); keys live only in the hosting dashboards.
- Row-level security on every table, so the public Supabase key can read and write nothing.
  Stored PDFs are in a private bucket and served only through the API.
- CORS allows only the front end's exact address; security headers and a content security policy are
  set on both hosts.
- Uploads are checked to be real PDFs, size-limited, and rate-limited per visitor.

## Limits you should know about

- **No sign-in.** Anyone with the address can use it. That suits a demo with synthetic data and is
  wrong for real records. Accounts and per-company data are the first thing a real deployment needs.
  The shared demo project is read-only, so every visitor finds it as the first did; **Make my own copy**
  gives you an editable copy (no model calls) in which you can correct, confirm and record decisions.
- **Free hosting.** The API sleeps when idle, so the first request after a quiet spell can take up to a
  minute (the page says so while it waits). The model's free tier allows about 20 requests a day per
  model, so reading many new documents in one day is limited. The demo project is already read.
- **PDFs with a text layer.** Scanned images without text are not read; the app says so instead of
  guessing.
- **Scope.** It reconciles quantities, unit prices, missing documents and duplicates. It does not do
  accounting, payments, inventory or supplier marketplaces.

## Run it locally

You need Go 1.25 or newer, Node 22 or newer, Git and PostgreSQL 16 installed (only its
programs are used, see below), plus `pdftotext` to read the text out of uploaded PDFs: from
Xpdf (it ships with Git for Windows) or Poppler (`apt install poppler-utils`). If the server
cannot find it, it says so when it starts; set `PDFTOTEXT_PATH` in `backend/.env` to its full
path. On Windows:

**1. The database, once.** This creates a private PostgreSQL server inside the project
(in `.local/`, which Git ignores) on port 5433. It does not touch any PostgreSQL you
already have, and nobody needs to know an existing password: everything is generated.

```
powershell -ExecutionPolicy Bypass -File scripts\dev-db.ps1 setup
```

Run it in a normal PowerShell window and leave that window open: the database server runs
while it does. Later: `scripts\dev-db.ps1 start`, `stop` and `status`. The script writes
`backend/.env` (ignored by Git) with the connection settings. Add your own `GEMINI_API_KEY` and
`GEMINI_MODEL` there to enable reading; without them you can still enter values by hand.

**2. The API and the web app**, in two more terminals:

```
# the API (http://localhost:8080). It creates its tables on start.
cd backend
go run ./cmd/server

# the web app (http://localhost:5173)
cd frontend
npm install
npm run dev
```

Open http://localhost:5173. The footer says "Server connected" when the web app can reach
the API and the API can reach the database. In development the web app forwards requests
for `/api` to the API, so there is nothing else to configure.

**3. The sample documents.** [`samples/`](samples/) holds 22 synthetic PDFs in five scenarios.
Upload a scenario's four documents to a new project to watch the pipeline work.

**Checks:**

```
cd backend && go vet ./... && go test ./...
cd frontend && npm run build && npm run lint
```

The database tests run when `DATABASE_URL_TEST` is set (it is, in `backend/.env`; export
it to run them) and are skipped otherwise. They wipe the database named in that variable,
so they refuse to run unless its name ends in `_test`.

Tables are created by numbered files in `backend/internal/store/migrations/`, applied once
each in order. To change the schema, add a new file; never edit one that has been applied.

## More

- [`docs/DEPLOY.md`](docs/DEPLOY.md): putting it online on free plans (Vercel, Render, Supabase).
- [`docs/BACKUP.md`](docs/BACKUP.md): saving and restoring the data and PDFs.
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md), [`docs/DATABASE.md`](docs/DATABASE.md),
  [`docs/MVP.md`](docs/MVP.md), [`docs/PLAN.md`](docs/PLAN.md): design and plan.

## Licence

Apache License 2.0. See [LICENSE](LICENSE).
