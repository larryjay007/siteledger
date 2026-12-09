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
7. **Investigate.** On a finding, one bounded, read-only AI agent can look through that purchase's
   documents with a fixed set of tools and write a report of what the records establish, what is still
   unexplained, what evidence they do not contain, and what is worth checking next. See
   [The Investigator](#the-investigator).

A partial delivery is not a shortage: if 60 of 100 have arrived and the rest is promised for a date,
that is reported as "still to be delivered", not as a problem.

## The rules it keeps

| Rule | How it is enforced |
|---|---|
| The model never does arithmetic | All totals use exact decimal fractions (`math/big.Rat`) in Go. Quantities travel as decimal text, never floating point. |
| The model is never the sole authority | It reads documents, and the Investigator reads records. Matching, grouping and every finding come from deterministic Go code that a person can inspect, and a person decides. |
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

- **Quantity differences:** invoiced against received (high priority), received against dispatched,
  and received against ordered. When a quantity was billed but not recorded as received, the finding
  also says what it comes to at the invoice's own printed unit price (for example 8 lengths x 9,500.00 =
  76,000.00), worked out exactly in Go. That is shown only when the invoices print one single price for
  the material; it adds no tax and no discount.
- **Unit price differences** between the order and the invoice.
- **A row's own arithmetic:** quantity x unit price against the line total printed on the same row.
- **A missing document** in a purchase.
- **Duplicate invoices:** copies that agree are counted once and flagged; **copies that disagree**
  (same invoice number, different contents) are *not* counted at all until a person checks, and the
  finding says what differs.
- **Materials kept apart:** two rows that read alike but state different specifications (for example a
  different size or grade) are different materials. A specification stated on one document and not
  confirmed by another is raised as a question, never merged on a guess.
- **Documents held out, not guessed:** a document that contradicts the rest of its purchase is held out
  of the figures, with the reason, and nothing about it is discarded. An invoice that covers several
  orders carries the order on each row; until a person fills those in, it is held out rather than
  placed on one order.
- **A promised delivery:** a balance promised for a later date is "still to be delivered", shown with
  the document, page and words that promise it. Once that day has passed it reads "needs review: find
  out whether it arrived". It is never called a shortage.

Which differently-worded rows were treated as one material is shown on the row ("Worded 4 ways, treated
as one material") with the document and page of each wording. That grouping is done by fixed spelling
and specification rules in Go, not by the model.

### The Investigator

One agent, on one finding at a time. It is **bounded** (at most 6 model calls and 60 seconds, then it must
stop), **read-only** (it has six tools that only read: the finding, the purchase, a document, a page, a
search across the project's pages, and the finding's history; it cannot change a value, a status or a
note) and **checked** (it never writes a number or a quotation itself).

- Every tool result is a labelled fact (`F1`, `F2`, ...) holding an exact value, its document, page and
  quoted text, or a statement from the program (for example "searched all 4 pages for 'damaged': no page
  matches").
- The model's report is a list of statements, each saying which facts it rests on, with figures written
  as placeholders such as `{F5}`. **Go** substitutes the exact values, checks every quotation against the
  stored page text, and removes any statement that states a figure itself, names a fact that does not
  exist, rests on an earlier AI report, gives a cause as established, or accuses anyone.
  Removed statements are counted on the page with the reason; they are never shown as findings.
- "Money at stake" is the program's own figure (quantity difference x the invoice's printed unit price);
  the model does not choose it.
- It runs in the background and the page shows the steps as they really happen. One runs at a time on
  the whole site and the site-wide daily limit of model calls is `INVESTIGATOR_DAILY_CALLS` (default 10),
  so it cannot exhaust the free model quota. An investigation records the confirmed data it looked at;
  if a document is later corrected it is marked **out of date** instead of being silently trusted.
- The shared demo shows a stored investigation only; **Make my own copy** lets you run one.

The design is in [`docs/AGENT_PLAN.md`](docs/AGENT_PLAN.md).

### Tested

More than 400 automated Go test functions (as of this writing) cover matching, reconciliation (including exact
decimals such as 0.3, partial deliveries, conflicting invoice copies and the "missing is not zero" rule),
the HTTP API (including that the read-only demo refuses every write), storage, migrations, the rate
limiter and the Investigator (its tools, the checks on its report, and a whole investigation run through
the real database with a scripted model). New tests are checked by mutation: the code is deliberately broken to confirm a test
fails; a test that survives is rewritten until it catches the break. A test also guarantees that row-level security is enabled on every database table. CI runs on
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
- **Scope.** It reconciles quantities, unit prices, a row's arithmetic, missing documents and
  duplicates. It does not do accounting, payments, inventory or supplier marketplaces.
- **Four kinds of document.** It understands purchase orders, delivery notes, receiving reports and
  invoices. Credit notes, returns and re-issued invoices are not modelled: an invoice re-issued under the
  same number with different contents is held for a person to check, not counted.
- **Money is shown, not accounted.** An amount appears only when the invoices print one clear unit
  price. It is in whatever currency the paper uses (no currency is read), before tax, and is a reason to
  look, not a claim that money is owed.
- **The Investigator can be wrong or find nothing.** Its checks remove statements that break the rules
  but cannot make a true statement out of an incomplete record; it may stop early (the page says why) and
  its answer is a set of questions for a person, never a verdict. It is limited by the free model quota.
- **A person confirms what the model read.** The model can misread a page, which is why nothing is
  compared until a person has checked it beside the original and confirmed it.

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
