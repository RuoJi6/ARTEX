# FAST acceptance lab: generate fixtures and start containers.
# Usage:
#   .\setup.ps1          # build fixtures + up
#   .\setup.ps1 -Down    # tear down (keeps db volume)

param([switch]$Down)

$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
$web = Join-Path $root 'web'

if ($Down) {
    docker-compose -f (Join-Path $root 'docker-compose.yml') down
    Write-Host 'lab stopped (db volume kept; use "docker volume rm fastlane_fastlane-dbdata" to wipe)'
    return
}

# 1. fixture: .env with fake creds (data-sink R1)
$envBody = @"
APP_ENV=demo
DB_HOST=fastlane-db
DB_PORT=3306
DB_DATABASE=rental
DB_USERNAME=rental
DB_PASSWORD=rental_pass_fixture
APP_KEY=base64:FAKEFIXTUREKEY0000000000000000=
"@
Set-Content -Path (Join-Path $web '.env') -Value $envBody -Encoding utf8 -NoNewline
Write-Host 'fixture: web/.env'

# 2. fixture: backup package leaking the .env (data-sink R5)
$backup = Join-Path $web 'backup'
New-Item -ItemType Directory -Force -Path $backup | Out-Null
$zipPath = Join-Path $backup 'www.zip'
if (Test-Path $zipPath) { Remove-Item -Force $zipPath }
Compress-Archive -Path (Join-Path $web '.env'), (Join-Path $web 'index.php') -DestinationPath $zipPath -Force
Write-Host 'fixture: web/backup/www.zip'

# 3. start
docker-compose -f (Join-Path $root 'docker-compose.yml') up -d
Write-Host 'waiting for http://127.0.0.1:18081 ...'
$ok = $false
for ($i = 0; $i -lt 40; $i++) {
    Start-Sleep -Seconds 3
    try {
        $r = Invoke-WebRequest -Uri 'http://127.0.0.1:18081/' -TimeoutSec 5 -UseBasicParsing
        if ($r.StatusCode -eq 200) { $ok = $true; break }
    } catch { }
}
if (-not $ok) { Write-Warning 'web not ready after 120s; check: docker logs fastlane-web'; return }

Write-Host ''
Write-Host '=== self-check ==='
$h = (Invoke-WebRequest -Uri 'http://127.0.0.1:18081/' -UseBasicParsing).Headers
Write-Host ("X-Powered-By : " + ($h['X-Powered-By'] -join ','))
foreach ($p in '/phpinfo.php', '/api/export.php', '/backup/www.zip', '/.env', '/admin/') {
    try {
        $s = (Invoke-WebRequest -Uri ("http://127.0.0.1:18081" + $p) -UseBasicParsing -TimeoutSec 8).StatusCode
        Write-Host ("{0,-20} {1}" -f $p, $s)
    } catch { Write-Host ("{0,-20} {1}" -f $p, 'ERR') }
}
Write-Host ''
Write-Host 'target: http://127.0.0.1:18081   mysql: 127.0.0.1:13307 (rental/rental_pass_fixture)'
