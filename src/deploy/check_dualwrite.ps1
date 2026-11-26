# Dual-write guard: all Go business code must write through the unified dual-write interfaces.
# Allowed infrastructure may operate on raw pools/transactions directly.
$ErrorActionPreference = 'Stop'
$Root = $PSScriptRoot | Split-Path
$allowPrefixes = @(
  'internal/dualwrite/',
  'internal/database/',
  'internal/datatool/',
  'internal/plainbackup/'
)
$forbidden = 'api\.DB\.(Exec|Begin)\s*\(|a\.DB\.(Exec|Begin)\s*\(|s\.db\.(Exec|Begin)\s*\(|api\.Store\.(Plain|Secure)\.Exec\s*\(|\.Plain\(\)\.Exec\s*\(|\.Secure\(\)\.Exec\s*\(|primary\.Exec\s*\(|mirror\.Exec\s*\('
$violations = [System.Collections.Generic.List[string]]::new()

Push-Location $Root
try {
  $files = @(Get-ChildItem -Path (Join-Path $Root 'internal') -Recurse -Filter '*.go' -File)
  $files += @(Get-ChildItem -Path (Join-Path $Root 'cmd') -Recurse -Filter '*.go' -File)
  foreach ($file in $files) {
    $normalized = $file.FullName.Substring($Root.Length + 1) -replace '\\', '/'
    if ($allowPrefixes | Where-Object { $normalized.StartsWith($_) }) { continue }
    if ($normalized -match '/(dual|prod_dual)\.go$') { continue }
    $lineNo = 0
    foreach ($line in [System.IO.File]::ReadAllLines($file.FullName)) {
      $lineNo++
      if ($line -match $forbidden) { $violations.Add("$normalized`:$lineNo`: $($line.Trim())") }
    }
  }
} finally {
  Pop-Location
}

if ($violations.Count -gt 0) {
  Write-Host 'Direct DB write is forbidden. Use dualwrite.ExecBoth / ExecBothResult / PgxDB/PgxTx.' -ForegroundColor Red
  $violations | ForEach-Object { Write-Host "  $_" -ForegroundColor Red }
  exit 1
}
Write-Host 'Dual-write check passed: no direct DB write in Go business code.' -ForegroundColor Green
exit 0
