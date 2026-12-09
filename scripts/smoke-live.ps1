<#
.SYNOPSIS
  Checks the LIVE shared demo against the numbers it is supposed to show, without changing anything.

.DESCRIPTION
  Run this after every deploy and before recording or presenting. It only reads, with one exception: it
  sends one DELETE for a row that does not exist, to confirm the demo REFUSES writes (it must answer 403;
  if the demo were not locked it would answer 404 and nothing would be deleted either way).

  It prints PASS or FAIL for each fact and exits with 1 if any fails, so a bad deploy cannot be mistaken
  for a good one. The numbers come from samples\manifest.json (synthetic data), not from this script's guesses.

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File scripts\smoke-live.ps1
  powershell -ExecutionPolicy Bypass -File scripts\smoke-live.ps1 -Api http://localhost:8080
#>
param(
  [string]$Api = 'https://siteledger-1.onrender.com',
  # The API sleeps when idle on the free plan; the first request can take about a minute.
  [int]$TimeoutSeconds = 150
)

$ErrorActionPreference = 'Stop'
$failures = 0

function Check([string]$name, [bool]$ok, [string]$detail) {
  if ($ok) { Write-Host ("PASS  {0}" -f $name) -ForegroundColor Green }
  else { Write-Host ("FAIL  {0}  ({1})" -f $name, $detail) -ForegroundColor Red; $script:failures++ }
}

function Get-Json([string]$path) {
  Invoke-RestMethod -Uri ($Api.TrimEnd('/') + $path) -TimeoutSec $TimeoutSeconds -Headers @{ Accept = 'application/json' }
}

Write-Host "Checking $Api (the first request may take a minute if the API was asleep)..."

$projects = @((Get-Json '/api/projects').projects)
# A visitor's own copy is also named "... SYNTHETIC DEMO) (your copy)" but is not locked; only the shared one is.
$demo = @($projects | Where-Object { $_.name -like '*SYNTHETIC DEMO*' -and $_.name -notlike '*(your copy)*' })
Check 'exactly one synthetic demo project exists' ($demo.Count -eq 1) "found $($demo.Count)"
if ($demo.Count -ne 1) { Write-Host 'Cannot go on without the demo project.'; exit 1 }
$id = $demo[0].id
Check 'the demo is read-only (locked)' ($demo[0].readOnly -eq $true) "readOnly = $($demo[0].readOnly)"

$docs = @((Get-Json "/api/projects/$id/documents").documents)
Check '22 documents' ($docs.Count -eq 22) "found $($docs.Count)"
$notConfirmed = @($docs | Where-Object { $_.status -ne 'verified' })
Check 'every document is confirmed' ($notConfirmed.Count -eq 0) "$($notConfirmed.Count) are not"

$rec = Get-Json "/api/projects/$id/reconciliation"
$purchases = @($rec.purchases)
Check '5 purchases' ($purchases.Count -eq 5) "found $($purchases.Count)"
$incomplete = @($purchases | Where-Object { -not $_.complete })
Check 'all 5 purchases complete' ($incomplete.Count -eq 0) "$($incomplete.Count) incomplete"

$findings = @()
foreach ($p in $purchases) { foreach ($f in @($p.findings)) { $findings += [pscustomobject]@{ purchase = $p.label; f = $f } } }
Check 'exactly 2 findings (B and E)' ($findings.Count -eq 2) "found $($findings.Count)"

$b = @($findings | Where-Object { $_.f.kind -eq 'quantity_mismatch' })
Check 'B: one quantity difference of 8 lengths' ($b.Count -eq 1 -and $b[0].f.difference -eq '8' -and $b[0].f.unit -eq 'lengths') ($b | ConvertTo-Json -Depth 3 -Compress)
if ($b.Count -eq 1) {
  Check 'B is on purchase PO/LKP2/0143' ($b[0].purchase -eq 'PO/LKP2/0143') $b[0].purchase
  Check 'B says what it comes to: 8 x 9,500 = 76,000' ($null -ne $b[0].f.atStake -and $b[0].f.atStake.amount -eq '76000' -and $b[0].f.atStake.unitPrice -eq '9500') ($b[0].f.atStake | ConvertTo-Json -Compress)
}

$e = @($findings | Where-Object { $_.f.kind -eq 'possible_duplicate' })
Check 'E: one duplicate-invoice finding for INV-2026-3380 x3' ($e.Count -eq 1 -and $e[0].f.summary -like '*INV-2026-3380*arrived 3 times*') ($e | ConvertTo-Json -Depth 3 -Compress)
if ($e.Count -eq 1) { Check 'E is on purchase PO/LKP2/0146' ($e[0].purchase -eq 'PO/LKP2/0146') $e[0].purchase }

$outstanding = @()
foreach ($p in $purchases) { foreach ($o in @($p.outstanding)) { $outstanding += [pscustomobject]@{ purchase = $p.label; o = $o } } }
Check 'C: exactly one balance still to be delivered' ($outstanding.Count -eq 1) "found $($outstanding.Count)"
if ($outstanding.Count -eq 1) {
  $c = $outstanding[0]
  Check 'C: 40 lengths on PO/LKP2/0144' ($c.purchase -eq 'PO/LKP2/0144' -and $c.o.quantity -eq '40') ($c | ConvertTo-Json -Depth 3 -Compress)
  # The delivery note's remarks promise the balance for 18 Dec 2026. The date must come from that promise
  # (with its words), not from the order's "Required by".
  Check 'C: promised for 2026-12-18, with its source quoted' ($c.o.scheduled -eq '2026-12-18' -and $null -ne $c.o.scheduledFrom -and $c.o.scheduledFrom.excerpt -like '*18 Dec 2026*') ($c.o | ConvertTo-Json -Depth 4 -Compress)
  Write-Host ("INFO  C overdue today: {0} (it turns true the day after 18 Dec 2026, which is correct)" -f $c.o.overdue)
}

$dash = Get-Json "/api/projects/$id/dashboard"
Check 'dashboard: 2 open findings' ($dash.discrepancies.open -eq 2) "open = $($dash.discrepancies.open)"
Check 'dashboard: open amount 76000' ($dash.discrepancies.openAmount.total -eq '76000') "total = $($dash.discrepancies.openAmount.total)"
Check 'dashboard names a first finding to look at' (-not [string]::IsNullOrEmpty($dash.discrepancies.firstOpenId)) 'firstOpenId is missing or empty'

# The demo must refuse a write. A row that does not exist is used, so nothing can be changed even if it did not.
$status = 0
try {
  Invoke-WebRequest -Method Delete -UseBasicParsing -TimeoutSec $TimeoutSeconds `
    -Uri ($Api.TrimEnd('/') + "/api/projects/$id/documents/00000000-0000-0000-0000-000000000000/line-items/00000000-0000-0000-0000-000000000000") | Out-Null
  $status = 200
} catch {
  if ($_.Exception.Response) { $status = [int]$_.Exception.Response.StatusCode }
}
Check 'a write to the demo is refused (403)' ($status -eq 403) "answered $status"

# The Investigator: a visitor cannot start one on the shared demo (the read-only guard answers before any
# model is called, so this costs nothing), and the demo shows only a stored investigation if one has been run.
if ($b.Count -eq 1) {
  $did = $b[0].f.discrepancyId
  $inv = Get-Json "/api/projects/$id/discrepancies/$did/investigations"
  $stored = @($inv.investigations)
  if ($stored.Count -eq 0) {
    Write-Host 'INFO  no stored investigation on finding B yet (the demo then shows none)'
  } else {
    $one = $stored[0]
    Check 'the stored investigation on B is completed' ($one.status -eq 'completed') "status = $($one.status)"
    Check 'the stored investigation on B is current (not out of date)' ($one.outOfDate -eq $false) "outOfDate = $($one.outOfDate)"
    Check 'the stored investigation has a checked report with claims' ($null -ne $one.report -and @($one.report.claims).Count -ge 1) ($one | ConvertTo-Json -Depth 2 -Compress)
    Check 'the stored investigation names the program-computed 76000 as the money at stake' ($null -ne $one.report -and $null -ne $one.report.exposure -and $one.report.exposure.amount -eq '76000') ($one.report.exposure | ConvertTo-Json -Compress)
  }
  $post = 0
  try {
    Invoke-WebRequest -Method Post -UseBasicParsing -TimeoutSec $TimeoutSeconds -Uri ($Api.TrimEnd('/') + "/api/projects/$id/discrepancies/$did/investigations") | Out-Null
    $post = 200
  } catch {
    if ($_.Exception.Response) { $post = [int]$_.Exception.Response.StatusCode }
  }
  Check 'starting an investigation on the demo is refused (403)' ($post -eq 403) "answered $post"
}

Write-Host ''
if ($failures -eq 0) { Write-Host 'All checks passed.' -ForegroundColor Green; exit 0 }
Write-Host ("{0} check(s) failed." -f $failures) -ForegroundColor Red
exit 1
