<#
.SYNOPSIS
  Creates the local PostgreSQL role and databases that SiteLedger needs.

.DESCRIPTION
  Creates (or updates) a role called "siteledger" that can log in but cannot create roles or
  databases, and two databases it owns: "siteledger" (the app) and "siteledger_test"
  (automated tests, which wipe their own data).

  The password for the "siteledger" role is generated here, written to backend\.env (which Git
  ignores) and never printed. Running the script again reuses it.

  To create the role, PostgreSQL asks for the password of its administrator account
  ("postgres"). You type that into PostgreSQL's own prompt. This script never reads it.

.PARAMETER SkipDatabase
  Only create backend\.env. Does not contact PostgreSQL.

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File scripts\setup-db.ps1
#>
param(
  [switch]$SkipDatabase,
  [string]$DbHost = 'localhost',
  [int]$Port = 5432
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$envFile = Join-Path $root 'backend\.env'

# ---- 1. The application password: reuse the one in backend\.env, or generate a new one.
$password = $null
if (Test-Path $envFile) {
  $line = Get-Content $envFile | Where-Object { $_ -match '^DATABASE_URL=postgres://siteledger:([^@]+)@' } | Select-Object -First 1
  if ($line) { $password = [regex]::Match($line, '^DATABASE_URL=postgres://siteledger:([^@]+)@').Groups[1].Value }
}
if (-not $password) {
  # Letters and digits only, so the password can sit inside a URL without escaping.
  $bytes = New-Object byte[] 24
  [System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
  $alphabet = 'abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789'
  $password = -join ($bytes | ForEach-Object { $alphabet[$_ % $alphabet.Length] })
  Write-Host 'Generated a new password for the siteledger role.'
} else {
  Write-Host 'Reusing the password already in backend\.env.'
}

$content = @(
  '# Local development settings. This file is ignored by Git. Never commit it.'
  "DATABASE_URL=postgres://siteledger:$password@${DbHost}:$Port/siteledger"
  "DATABASE_URL_TEST=postgres://siteledger:$password@${DbHost}:$Port/siteledger_test"
)
Set-Content -Path $envFile -Value $content -Encoding ASCII
Write-Host "Wrote $envFile"

if ($SkipDatabase) {
  Write-Host 'Skipped PostgreSQL (-SkipDatabase).'
  return
}

# ---- 2. Find psql.
$psql = (Get-Command psql -ErrorAction SilentlyContinue).Source
if (-not $psql) {
  $psql = Get-ChildItem 'C:\Program Files\PostgreSQL\*\bin\psql.exe' -ErrorAction SilentlyContinue |
    Sort-Object FullName -Descending | Select-Object -First 1 -ExpandProperty FullName
}
if (-not $psql) { throw 'psql was not found. Install PostgreSQL or add its bin folder to PATH.' }
Write-Host "Using $psql"

# ---- 3. Create the role and databases. The SQL goes in through standard input, so the
#         password never appears on a command line.
$sql = @'
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'siteledger') THEN
    CREATE ROLE siteledger LOGIN PASSWORD '__PASSWORD__' NOSUPERUSER NOCREATEDB NOCREATEROLE;
  ELSE
    ALTER ROLE siteledger LOGIN PASSWORD '__PASSWORD__';
  END IF;
END
$$;
SELECT 'CREATE DATABASE siteledger OWNER siteledger'
  WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'siteledger') \gexec
SELECT 'CREATE DATABASE siteledger_test OWNER siteledger'
  WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'siteledger_test') \gexec
'@ -replace '__PASSWORD__', $password

Write-Host ''
Write-Host 'PostgreSQL will now ask for the password of its "postgres" administrator account.'
Write-Host 'Type it there. Nothing you type is shown, stored or sent anywhere else.'
Write-Host ''

$sql | & $psql -h $DbHost -p $Port -U postgres -d postgres -v ON_ERROR_STOP=1 -q
if ($LASTEXITCODE -ne 0) { throw "psql failed with exit code $LASTEXITCODE. Check the postgres password and try again." }

Write-Host ''
Write-Host 'Done. The role "siteledger" and the databases "siteledger" and "siteledger_test" exist.'
Write-Host 'Connection settings are in backend\.env.'
