# Runs the Go and web unit/integration test suites.
param([switch]$GoOnly, [switch]$WebOnly)
. (Join-Path $PSScriptRoot 'common.ps1')
Push-Location $RepoRoot
try {
    if (-not $WebOnly) { Invoke-Checked go @('test', './...') }
    if (-not $GoOnly) {
        Push-Location web
        try { Invoke-Checked npm @('test') } finally { Pop-Location }
    }
} finally { Pop-Location }
