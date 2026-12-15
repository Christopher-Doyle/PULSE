# Shared helpers for the PULSE PowerShell scripts.
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$script:RepoRoot = Split-Path -Parent $PSScriptRoot
$script:BinDir = Join-Path $RepoRoot 'bin'
$script:VersionPkg = 'github.com/Christopher-Doyle/PULSE/internal/version'

function Invoke-Checked {
    param([Parameter(Mandatory)][string]$Command, [string[]]$Arguments = @())
    & $Command @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Command $($Arguments -join ' ') failed with exit code $LASTEXITCODE" }
}

function Get-Commit {
    $c = (& git -C $RepoRoot rev-parse --short=12 HEAD 2>$null)
    if (-not $c) { return 'unknown' }
    return $c.Trim()
}

function Get-LdFlags {
    param([string]$Version = 'dev')
    return "-s -w -X $VersionPkg.Version=$Version -X $VersionPkg.Commit=$(Get-Commit)"
}

function Build-Web {
    Push-Location (Join-Path $RepoRoot 'web')
    try {
        if (-not (Test-Path 'node_modules')) { Invoke-Checked npm @('ci') }
        Invoke-Checked npm @('run', 'build')
    } finally { Pop-Location }
}

function Build-Binary {
    param(
        [Parameter(Mandatory)][ValidateSet('server', 'agent')][string]$Name,
        [string]$Version = 'dev'
    )
    New-Item -ItemType Directory -Force $BinDir | Out-Null
    $out = Join-Path $BinDir "pulse-$Name.exe"
    Push-Location $RepoRoot
    try { Invoke-Checked go @('build', '-trimpath', '-ldflags', (Get-LdFlags $Version), '-o', $out, "./cmd/$Name") }
    finally { Pop-Location }
    return $out
}
