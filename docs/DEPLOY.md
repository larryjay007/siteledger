# Deploying SiteLedger on free plans

This is the setup that runs the live demo. It costs nothing and needs no payment card.

| Part | Where | Why |
|---|---|---|
| Web pages | Vercel (Hobby plan) | Builds the React app from the repository and serves it |
| API | Render (free Web Service, Docker) | Runs the Go server and `pdftotext` from the `Dockerfile` |
| Database | Supabase (free plan, PostgreSQL) | Stores everything except the PDFs |
| PDF files | Supabase Storage (private bucket) | Render's disk is wiped on every deploy and restart, so files must not live there |

Plans and limits change. Check each host's pricing page before relying on a figure here.

## What each piece needs

**Keys and passwords never go in Git or in chat.** They are pasted into each host's own settings
form. The Supabase *service* key and the database password must never reach the web pages.

### 1. Supabase

1. Create a project (note the region, and keep the database password in a password manager).
2. **Database address:** Project Settings, Database, Connection string, **Session pooler** (port 5432).
   It works over IPv4 and supports the prepared statements the server uses. The "direct" address is
   IPv6-only and fails from Render.
3. **Storage:** create a **private** bucket named `siteledger-docs`.
4. **Keys:** Project Settings, API keys. The server needs the *secret* key (`sb_secret_...`) and the project
   URL. Do not use the publishable key for the server.
5. The tables are created by the server on first start (numbered migrations). Migration 0007 turns on
   row-level security for every table, so the public key can read and write nothing.

### 2. Render (API)

New, Web Service, connect the GitHub repository, then:

- Language **Docker**; Root Directory, Build Context and Dockerfile Path left empty / `.` / `./Dockerfile`.
- Instance type **Free**. Pick a region near your Supabase project.
- Health Check Path: `/api/health`.
- Environment variables:

  | Variable | Value |
  |---|---|
  | `DATABASE_URL` | the Supabase **session pooler** connection string |
  | `STORAGE_BACKEND` | `supabase` (without it files go to Render's temporary disk) |
  | `SUPABASE_URL` | the project URL |
  | `SUPABASE_SERVICE_KEY` | the secret key |
  | `SUPABASE_BUCKET` | `siteledger-docs` |
  | `GEMINI_API_KEY` | your key |
  | `GEMINI_MODEL` | for example `gemini-3.1-flash-lite` |
  | `INVESTIGATOR_DAILY_CALLS` | optional: the most model calls the Investigator may use in 24 hours across the whole site (default 10; `0` switches the Investigator off) |
  | `ALLOWED_ORIGINS` | the Vercel address, exactly, with no trailing slash |

On start the server checks that it can store, read back and delete a test file in the bucket, and logs
the result. If it says file storage failed, nothing else will work for uploads.

**Deploying:** turn on Auto-Deploy for the branch. If a push does not appear to deploy, use
Manual Deploy, Deploy latest commit. Check `/api/health` afterwards.

### 3. Vercel (web pages)

Import the repository, then:

- Root Directory `frontend`, Framework Vite, build `npm run build`, output `dist`.
- Environment variable `VITE_API_URL` = the Render address (no trailing slash). It is baked in at build
  time, so changing it needs a redeploy.
- `frontend/vercel.json` sets the single-page-app rewrite, the security headers and a content security
  policy. If you change the API address, change `connect-src` and `frame-src` there too.

Finally, put the Vercel address into Render's `ALLOWED_ORIGINS` and redeploy Render.

## Checking it

```
curl https://<api>/api/health          # {"database":"ok","service":"siteledger-api","status":"ok"}
```

Then open the Vercel address, open the demo project, and open a document: the PDF should appear beside
its values. Upload a sample scenario, read it, confirm it, and look at the reconciliation.

After every deploy, and before recording or presenting, run the read-only smoke check. It reads the live
demo and prints PASS or FAIL for each number it should show (22 confirmed documents, 5 complete
purchases, the 8-length difference worth 76,000.00, the triplicate invoice, the 40 lengths promised for
18 Dec, and that a write is refused), and exits 1 if any fails:

```
powershell -ExecutionPolicy Bypass -File scripts\smoke-live.ps1
```

## How it starts

The container starts as root only to make the mounted directory writable, then runs the server as the
unprivileged user `siteledger` (`deploy/entrypoint.sh`). The server applies any new database migrations
before it accepts requests, retries the database connection for about 30 seconds (a free database may be
waking up), and reports a missing `pdftotext` or an unusable file store in its log at startup.

## What CI checks

Every push builds the image and starts it beside a throwaway PostgreSQL. It checks that the pages and a
reloaded deep link are served, that an unknown `/api/...` address is a JSON 404 and not a web page, that
the server is not running as root, that `pdftotext` exists, and that a sample PDF can be uploaded, stored
and read. If that job is green, the image will start on a host that follows the steps above.

## Free-plan limits

| Limit | Effect |
|---|---|
| Render sleeps after 15 minutes without a request | The first request afterwards takes about a minute. The page shows a "waking the server" notice and retries reads. |
| Render free: 750 hours a month, shared by all free services in the workspace | One always-on service fits; a second one running all month would exhaust it. |
| Supabase free pauses a project after a week of inactivity | Any request to the health check touches the database; a scheduled ping avoids it. |
| Supabase free: 500 MB database, 1 GB files, 50 MB per file | The app limits uploads to 20 MB. |
| Gemini free tier: about 20 requests a day per model | Reading many new documents in one day is limited. The demo project is already read. |
| No automatic downloadable backups on the free plan | Run the backup tool: see [`BACKUP.md`](BACKUP.md). |

## Known limits of the demo

- **No sign-in.** Anyone with the address can use it. Writes are rate-limited per visitor, but that is a
  guard against runaway scripts, not access control. Accounts are the first thing real records would need.
  The shared demo project is read-only so one visitor cannot spoil it for the next; "Make my own copy"
  gives each visitor an editable copy (no model calls). Projects people create are open to everyone.
- **One API instance.** Rate-limit counters are in memory and reset on restart.
