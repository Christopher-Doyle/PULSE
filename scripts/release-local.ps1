# Release archives (Windows twin of release.sh): builds the dashboard, then
# pulse-server and pulse-agent for each supported target, packs each target
# with the licence, README and changelog, and writes SHA256SUMS to dist\.
#
#   .\scripts\release-local.ps1 -Version 1.0.0
param([string]$Version = 'dev')
. (Join-Path $PSScriptRoot 'common.ps1')

$dist = Join-Path $RepoRoot 'dist'
if (Test-Path $dist) { Remove-Item -Recurse -Force $dist }
New-Item -ItemType Directory -Force $dist | Out-Null
Build-Web

$targets = @('windows/amd64', 'linux/amd64', 'linux/arm64', 'darwin/arm64')
$ldflags = Get-LdFlags $Version
Push-Location $RepoRoot
try {
    foreach ($t in $targets) {
        $os, $arch = $t -split '/'
        $ext = if ($os -eq 'windows') { '.exe' } else { '' }
        $name = "pulse_${Version}_${os}_${arch}"
        $stage = Join-Path $dist $name
        New-Item -ItemType Directory -Force $stage | Out-Null
        $env:CGO_ENABLED = '0'; $env:GOOS = $os; $env:GOARCH = $arch
        try {
            foreach ($cmd in 'server', 'agent') {
                Invoke-Checked go @('build', '-trimpath', '-ldflags', $ldflags, '-o', (Join-Path $stage "pulse-$cmd$ext"), "./cmd/$cmd")
            }
        } finally { Remove-Item Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue }
        Copy-Item LICENSE, README.md, CHANGELOG.md $stage
        if ($os -eq 'windows') {
            Compress-Archive -Path $stage -DestinationPath (Join-Path $dist "$name.zip")
        } else {
            Invoke-Checked tar @('-C', $dist, '-czf', (Join-Path $dist "$name.tar.gz"), $name)
        }
        Remove-Item -Recurse -Force $stage
    }
} finally { Pop-Location }

$lines = Get-ChildItem $dist -Filter 'pulse_*' | Sort-Object Name | ForEach-Object {
    '{0}  {1}' -f (Get-FileHash -Algorithm SHA256 $_.FullName).Hash.ToLower(), $_.Name
}
[IO.File]::WriteAllText((Join-Path $dist 'SHA256SUMS'), ($lines -join "`n") + "`n")
Get-Content (Join-Path $dist 'SHA256SUMS')
