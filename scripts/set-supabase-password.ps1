# Asks for the Supabase database password (typed hidden, never shown or logged) and writes it into the
# SUPABASE_DATABASE_URL line of backend\.env.supabase. Use it instead of editing the file by hand, so a
# stray bracket, quote or space cannot end up in the connection string.
#
#   powershell -ExecutionPolicy Bypass -File scripts\set-supabase-password.ps1

$path = Join-Path $PSScriptRoot '..\backend\.env.supabase'
$lines = [System.IO.File]::ReadAllLines($path)
$line = $lines | Where-Object { $_ -match '^SUPABASE_DATABASE_URL=' } | Select-Object -First 1
$m = [regex]::Match([string]$line, '^SUPABASE_DATABASE_URL=(?<head>[a-z]+://[^:@]*:)(?<pw>.*)(?<tail>@[^@]+)$')
if (-not $m.Success) {
    Write-Host 'The SUPABASE_DATABASE_URL line in backend\.env.supabase is not in the expected shape (user:password@host:port/db).'
    exit 1
}

$secure = Read-Host 'Type the Supabase database password (letters and digits only; nothing will show as you type)' -AsSecureString
$password = [System.Net.NetworkCredential]::new('', $secure).Password
if ($password.Length -lt 8 -or $password -notmatch '^[A-Za-z0-9]+$') {
    Write-Host 'The password must be at least 8 characters, letters and digits only. Nothing was changed.'
    exit 1
}

$new = 'SUPABASE_DATABASE_URL=' + $m.Groups['head'].Value + $password + $m.Groups['tail'].Value
$out = foreach ($l in $lines) { if ($l -match '^SUPABASE_DATABASE_URL=') { $new } else { $l } }
[System.IO.File]::WriteAllLines($path, $out)
Write-Host ('Saved. The password has {0} characters. You can close this tab.' -f $password.Length)
