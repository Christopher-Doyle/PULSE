# Runs formatting, vet, staticcheck, govulncheck and the web linters.
. (Join-Path $PSScriptRoot 'common.ps1')
Push-Location $RepoRoot
try {
    $unformatted = & gofmt -l .
    if ($unformatted) { throw "gofmt needed for:`n$unformatted" }
    Invoke-Checked go @('vet', './...')
    Invoke-Checked go @('run', 'honnef.co/go/tools/cmd/staticcheck@v0.8.2', './...')
    Invoke-Checked go @('run', 'golang.org/x/vuln/cmd/govulncheck@v1.11.0', './...')
    Push-Location web
    try {
        Invoke-Checked npm @('run', 'lint')
        Invoke-Checked npm @('run', 'typecheck')
        Invoke-Checked npm @('run', 'format:check')
    } finally { Pop-Location }
} finally { Pop-Location }
