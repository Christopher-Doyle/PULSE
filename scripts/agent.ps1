# Builds the agent binary into .\bin.
param([string]$Version = 'dev')
. (Join-Path $PSScriptRoot 'common.ps1')
$exe = Build-Binary agent $Version
Write-Host "Built $exe"
