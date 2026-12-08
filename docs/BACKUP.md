# Backups

The hosted database runs PostgreSQL 17, and a locally installed `pg_dump` is often older, in which case
`pg_dump` refuses to connect. SiteLedger therefore ships its own backup tool that needs only Go.

## Save a backup

From the `backend` folder, with `backend/.env.supabase` filled in:

```powershell
go run ./cmd/backup
```

It writes a folder `backend/backups/<date-time>/` holding:

- `db/<table>.jsonl`: every row of every table, one JSON object per line, read in a single read-only
  snapshot so the tables agree with each other.
- `files/`: every uploaded PDF, each checked against the SHA-256 recorded when it was uploaded. A damaged
  download stops the backup instead of being saved.
- `manifest.json`: row counts and file checksums, used to verify a restore.

The `backups` folder is ignored by Git. Keep copies somewhere private; they hold the project's data.

## Restore a backup

Into an empty database that already has the tables:

```powershell
go run ./cmd/backup -restore backups\2026-12-08_210908
```

Into a brand-new empty Supabase project (creates the tables first):

```powershell
go run ./cmd/backup -restore backups\2026-12-08_210908 -migrate
```

Point `-env` at another settings file to restore somewhere else. The restore refuses to write into a
database that already holds data, checks every PDF against its checksum before touching the database, and
restores all rows in one transaction: everything arrives or nothing does. When `SUPABASE_URL` is set it
also uploads the PDFs and reads each one back to verify it.

## How this was verified

A backup of the live deployment (2 projects, 26 documents, 26 PDFs) was restored into an empty schema of a
separate local database. A content hash of every one of the nine tables matched the live database, and a
second restore into the now non-empty schema was refused.

## What it does not do

Supabase's free plan keeps no downloadable automatic backups, so running this tool is the backup. Run it
before any risky change, and again before the demo.
