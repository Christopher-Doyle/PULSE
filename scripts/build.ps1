# Builds the dashboard and both binaries into .\bin.
param([string]$Version = 'dev', [switch]$SkipWeb)
. (Join-Path $PSScriptRoot 'common.ps1')
if (-not $SkipWeb) { Build-Web }
Build-Binary server $Version | Out-Null
Build-Binary agent $Version | Out-Null
Write-Host "Built pulse-server.exe and pulse-agent.exe in $BinDir"
