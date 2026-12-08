# Deploying SiteLedger

SiteLedger runs as **one container** (the Go server, the built web pages and `pdftotext`) plus a
PostgreSQL database and a volume for the uploaded PDFs. The steps below use
[Railway](https://railway.com), because it gives all three in one place, deploys straight from the
GitHub repository, and needs no command-line tools. Any host that runs a Dockerfile, offers
PostgreSQL and can mount a persistent volume works the same way.

## Why this host

| Need | Why it rules hosts in or out |
|---|---|
| Runs a Dockerfile | `pdftotext` is a system program, so a plain "Node" or "Go" runtime is not enough |
| **Persistent volume** | Uploaded PDFs are stored on disk. Render's free plan has no persistent disk and also sleeps after 15 minutes idle, so documents would vanish mid-demo |
| PostgreSQL next to the app | One bill, one dashboard, a private network between them |

Plans and prices change. Check the host's pricing page before relying on any figure.

## What you do (about 10 minutes)

Creating the account and entering the key are yours to do: an account is tied to you, and the
Gemini key must never pass through chat or Git.

1. **Sign up** at railway.com with your GitHub account.
2. **New Project, Deploy from GitHub repo**, and choose `larryjay007/siteledger`. Give Railway access
   to that one repository only. It finds the `Dockerfile` by itself (`railway.json` says so).
3. **Add the database:** in the project, `+ New`, `Database`, `Add PostgreSQL`.
4. **Connect them.** Open the app service, `Variables`, and add:

   | Variable | Value |
   |---|---|
   | `DATABASE_URL` | `${{Postgres.DATABASE_URL}}` (Railway offers this as a reference) |
   | `GEMINI_API_KEY` | your key, pasted into Railway's form |
   | `GEMINI_MODEL` | the model name, for example `gemini-3.5-flash-lite` |

   Nothing else is needed: `PORT` is set by Railway, and the image already sets `STATIC_DIR`,
   `STORAGE_DIR` and `PDFTOTEXT_PATH`.
5. **Add the volume:** app service, `Settings`, `Volumes`, mount path `/data`.
6. **Get an address:** `Settings`, `Networking`, `Generate Domain`.
7. Wait for the deploy to turn green, then open `https://<your-domain>/api/health`. It should say
   `"status":"ok"` and `"database":"ok"`. The site itself is at `https://<your-domain>/`.

## How it starts

The container starts as root only to make the mounted volume writable, then runs the server as the
unprivileged user `siteledger` (`deploy/entrypoint.sh`). The server applies any new database
migrations before it accepts requests, and reports a missing `pdftotext` or an unwritable volume in
its log at startup.

## What CI checks

Every push builds the image and starts it beside a throwaway PostgreSQL. It checks that the pages and
a reloaded deep link are served, that an unknown `/api/...` address is a JSON 404 and not a web page,
that the server is not running as root, that `pdftotext` exists, and that a sample PDF can be uploaded,
stored on the volume and read. If that job is green, a host that follows the steps above will start.

## Known limits

- **Model quota.** On Google's free tier each model allows about 20 requests a day. Reading the 22
  sample documents uses more than one model's daily quota, so a fresh deployment cannot read them all
  in one day on the free tier.
- **Single volume, single instance.** Files live on one volume, so run exactly one instance of the
  app. Moving to object storage would mean a new implementation of the `storage.Storage` interface.
- **No sign-in.** Anyone with the address can use the app. That is fine for a demo with synthetic data
  and wrong for real records.
