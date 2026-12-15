# Load benchmark: a fresh pulse-server on port 4322, 10 replayed agents at the
# default 5 s sample interval, plus one real pulse-agent, with the server's
# and the agent's CPU and memory sampled once a second. See docs/benchmark.md.
param(
    [int]$Devices = 10,
    [string]$Duration = '30m',
    [double]$Speed = 20,
    [int]$Port = 4322,
    [switch]$SkipBuild
)
. (Join-Path $PSScriptRoot 'common.ps1')
if (-not $SkipBuild) { & (Join-Path $PSScriptRoot 'build.ps1') }

$work = Join-Path $BinDir 'benchmark'
$data = Join-Path $work 'data'
if (Test-Path $data) { Remove-Item -Recurse -Force $data }
New-Item -ItemType Directory -Force $data | Out-Null
$loadgen = Join-Path $BinDir 'loadgen.exe'
Push-Location $RepoRoot
try { Invoke-Checked go @('build', '-o', $loadgen, './tools/loadgen') } finally { Pop-Location }

$env:APP_PORT = "$Port"
$env:DATA_DIR = $data
$env:LOG_LEVEL = 'warn'
$server = Start-Process -FilePath (Join-Path $BinDir 'pulse-server.exe') -ArgumentList 'serve' -PassThru -NoNewWindow
try {
    $origin = "http://127.0.0.1:$Port"
    $ready = $false
    for ($i = 0; $i -lt 60 -and -not $ready; $i++) {
        try { $ready = (Invoke-WebRequest -UseBasicParsing "$origin/health/ready").StatusCode -eq 200 } catch { Start-Sleep -Milliseconds 500 }
    }
    if (-not $ready) { throw "pulse-server did not become ready on $origin" }
    $out = Join-Path $work 'result.json'
    Invoke-Checked $loadgen @('-server', $origin, '-devices', "$Devices", '-duration', $Duration, '-speed', "$Speed",
        '-watch', "server=$($server.Id)", '-agent', (Join-Path $BinDir 'pulse-agent.exe'), '-data', $data, '-out', $out)
    Write-Host "Result written to $out"
} finally {
    Stop-Process -Id $server.Id -ErrorAction SilentlyContinue
    Remove-Item Env:APP_PORT, Env:DATA_DIR, Env:LOG_LEVEL -ErrorAction SilentlyContinue
}
