# One command: build everything and start the server in synthetic demo mode.
param([switch]$SkipBuild)
. (Join-Path $PSScriptRoot 'common.ps1')
if (-not $SkipBuild) { & (Join-Path $PSScriptRoot 'build.ps1') }
$server = Join-Path $BinDir 'pulse-server.exe'
Write-Host 'Starting PULSE demo on http://127.0.0.1:4320 (synthetic data, Ctrl+C to stop)'
& $server demo
