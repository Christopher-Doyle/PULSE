# README screenshots of the synthetic demo, written to docs\screenshots.
# Builds the dashboard, then runs the Playwright capture against
# `pulse-server demo` on port 4322.
. (Join-Path $PSScriptRoot 'common.ps1')
Build-Web
Push-Location (Join-Path $RepoRoot 'web')
try {
    $env:README_SHOTS = '1'
    Invoke-Checked npx @('playwright', 'test', 'e2e/readme.spec.ts')
} finally {
    Remove-Item Env:README_SHOTS -ErrorAction SilentlyContinue
    Pop-Location
}
