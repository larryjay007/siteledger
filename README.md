# SiteLedger

A construction records and procurement reconciliation platform.

SiteLedger helps small and medium general building contractors in Nigeria answer one
question about each purchase: **what was ordered, what was dispatched, what arrived, and
what was charged?** It reads the purchase order, dispatch note, receiving report and
invoice, groups the ones that belong together, compares them with ordinary arithmetic, and
shows every difference beside the evidence it came from.

Built solo for Zura Hack: Beta Edition (7 to 20 December 2026). All code in this repository
was written during the hackathon. All demo documents are synthetic and labelled as such.

**Status:** in development. The requirements, architecture, database design and plan are in
[`docs/`](docs/).

## Ground rules

- The AI model reads documents. It never does the arithmetic and never decides alone.
- A missing value stays missing. Nothing is invented.
- A difference is "needs review", never an accusation.
- Every value links back to the page and text it came from.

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
`backend/.env` (ignored by Git) with the connection settings.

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

## Licence

Apache License 2.0. See [LICENSE](LICENSE).
