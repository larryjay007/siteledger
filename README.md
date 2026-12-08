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

You need Go 1.25 or newer, Node 22 or newer and Git. Two terminals:

```
# Terminal 1: the API (http://localhost:8080)
cd backend
go run ./cmd/server

# Terminal 2: the web app (http://localhost:5173)
cd frontend
npm install
npm run dev
```

Open http://localhost:5173. The page shows "Server connected" when it can reach the API.
In development the web app forwards requests for `/api` to the API, so there is nothing
else to configure.

Checks:

```
cd backend && go vet ./... && go test ./...
cd frontend && npm run build && npm run lint
```

The database (PostgreSQL 16) is introduced in stage 2 of the [plan](docs/PLAN.md).

