<#
.SYNOPSIS
  Runs a private PostgreSQL for SiteLedger development, inside this project folder.

.DESCRIPTION
  This does not touch any PostgreSQL you already have installed. It uses that installation's
  programs (initdb, pg_ctl, psql) to create and run a separate database server whose files
  live in .\.local\pgdata, listening only on this computer, on port 5433.

  Nobody needs to know any existing PostgreSQL password: everything here is generated.
    - the administrator password is written to .local\pg-admin-password
    - the application password goes into backend\.env
  Both files are ignored by Git, and neither password is ever printed.

  Commands:
    setup   create the database server (first time only), start it, and create the
            "siteledger" role (it cannot create roles or databases) and two databases it
            owns: "siteledger" (the app) and "siteledger_test" (automated tests)
    start   start the server
    stop    stop the server
    status  say whether it is running

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File scripts\dev-db.ps1 setup
#>
param(
  [Parameter(Position = 0)]
  [ValidateSet('setup', 'start', 'stop', 'status')]
  [string]$Command = 'status',
  [int]$Port = 5433
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$local = Join-Path $root '.local'
$dataDir = Join-Path $local 'pgdata'
$logFile = Join-Path $local 'postgres.log'
$adminFile = Join-Path $local 'pg-admin-password'
$envFile = Join-Path $root 'backend\.env'

# ---- Find the PostgreSQL programs.
function Find-PgBin {
  $found = (Get-Command pg_ctl -ErrorAction SilentlyContinue).Source
  if ($found) { return Split-Path -Parent $found }
  $dir = Get-ChildItem 'C:\Program Files\PostgreSQL\*\bin\pg_ctl.exe' -ErrorAction SilentlyContinue |
    Sort-Object FullName -Descending | Select-Object -First 1
  if ($dir) { return Split-Path -Parent $dir.FullName }
  throw 'PostgreSQL programs were not found. Install PostgreSQL, or add its bin folder to PATH.'
}
$bin = Find-PgBin
$initdb = Join-Path $bin 'initdb.exe'
$pgctl = Join-Path $bin 'pg_ctl.exe'
$psql = Join-Path $bin 'psql.exe'

# A random password of letters and digits (safe to put inside a URL without escaping).
function New-Password {
  $bytes = New-Object byte[] 24
  [System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
  $alphabet = 'abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789'
  return -join ($bytes | ForEach-Object { $alphabet[$_ % $alphabet.Length] })
}

function Test-Running {
  & $pgctl -D $dataDir status *> $null
  return ($LASTEXITCODE -eq 0)
}

function Start-Db {
  if (Test-Running) { Write-Host "Already running on port $Port."; return }
  Write-Host "Starting PostgreSQL on port $Port ..."
  # The server that pg_ctl starts keeps running after pg_ctl returns, and it inherits pg_ctl's
  # output handles. If those were a pipe (as with "| Out-Null"), PowerShell would wait for
  # the pipe to close, which only happens when the server stops, so the script would hang
  # forever. So the output goes to files, and we wait for pg_ctl itself, not its children.
  $out = Join-Path $local 'pg_ctl.out'
  $err = Join-Path $local 'pg_ctl.err'
  $arguments = @('-D', "`"$dataDir`"", '-l', "`"$logFile`"", '-o', "`"-p $Port -c listen_addresses=localhost`"", '-w', '-t', '60', 'start')
  $process = Start-Process -FilePath $pgctl -ArgumentList $arguments -NoNewWindow -PassThru -RedirectStandardOutput $out -RedirectStandardError $err
  if (-not $process.WaitForExit(90000)) { throw "pg_ctl did not finish within 90 seconds. See $logFile" }
  # Do not trust $process.ExitCode here: PowerShell 5.1 returns an empty value for a process
  # started with -PassThru unless its handle was read first. Ask PostgreSQL itself instead.
  if (-not (Test-Running)) { throw "PostgreSQL did not start. See $logFile and $err" }
  Write-Host 'Running.'
}

switch ($Command) {
  'status' {
    if (-not (Test-Path (Join-Path $dataDir 'PG_VERSION'))) { Write-Host 'Not set up yet. Run: scripts\dev-db.ps1 setup'; return }
    if (Test-Running) { Write-Host "Running on port $Port." } else { Write-Host 'Set up, but not running. Run: scripts\dev-db.ps1 start' }
  }

  'start' {
    if (-not (Test-Path (Join-Path $dataDir 'PG_VERSION'))) { throw 'Not set up yet. Run: scripts\dev-db.ps1 setup' }
    Start-Db
  }

  'stop' {
    if (-not (Test-Running)) { Write-Host 'Not running.'; return }
    & $pgctl -D $dataDir -m fast -w stop | Out-Null
    Write-Host 'Stopped.'
  }

  'setup' {
    New-Item -ItemType Directory -Force -Path $local | Out-Null

    # 1. Create the server's files, once. The administrator ("postgres") password is
    #    generated and kept in .local\pg-admin-password.
    if (-not (Test-Path (Join-Path $dataDir 'PG_VERSION'))) {
      Write-Host 'Creating a new private PostgreSQL server ...'
      Set-Content -Path $adminFile -Value (New-Password) -Encoding ASCII
      & $initdb -D $dataDir -U postgres -A scram-sha-256 --pwfile=$adminFile -E UTF8 --locale=C | Out-Null
      if ($LASTEXITCODE -ne 0) { throw 'initdb failed.' }
    } else {
      Write-Host 'The private server already exists. Reusing it.'
    }
    if (-not (Test-Path $adminFile)) { throw "$adminFile is missing, so the administrator password is lost. Delete .local\pgdata and run setup again." }

    # 2. Start it.
    Start-Db

    # 3. The application password: reuse the one in backend\.env if there is one.
    $appPassword = $null
    if (Test-Path $envFile) {
      $line = Get-Content $envFile | Where-Object { $_ -match '^DATABASE_URL=postgres://siteledger:([^@]+)@' } | Select-Object -First 1
      if ($line) { $appPassword = [regex]::Match($line, '^DATABASE_URL=postgres://siteledger:([^@]+)@').Groups[1].Value }
    }
    if (-not $appPassword) { $appPassword = New-Password }

    # 4. Create the application role and the two databases. The SQL goes in through standard
    #    input and the administrator password through an environment variable, so neither
    #    appears on a command line.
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
'@ -replace '__PASSWORD__', $appPassword

    $env:PGPASSWORD = (Get-Content $adminFile -TotalCount 1).Trim()
    try {
      $sql | & $psql -h localhost -p $Port -U postgres -d postgres -w -v ON_ERROR_STOP=1 -q
      if ($LASTEXITCODE -ne 0) { throw "psql failed with exit code $LASTEXITCODE." }
    } finally {
      Remove-Item Env:PGPASSWORD -ErrorAction SilentlyContinue
    }

    # 5. Tell the backend how to connect.
    $content = @(
      '# Local development settings. This file is ignored by Git. Never commit it.'
      "DATABASE_URL=postgres://siteledger:$appPassword@localhost:$Port/siteledger"
      "DATABASE_URL_TEST=postgres://siteledger:$appPassword@localhost:$Port/siteledger_test"
    )
    Set-Content -Path $envFile -Value $content -Encoding ASCII

    Write-Host ''
    Write-Host 'Done. The role "siteledger" and the databases "siteledger" and "siteledger_test" exist.'
    Write-Host "Connection settings are in backend\.env. Server files are in .local\pgdata."
  }
}
