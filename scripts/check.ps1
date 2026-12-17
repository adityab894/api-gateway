# Run from the repository root with PowerShell 7 and local PostgreSQL binaries.
param([switch]$Dashboard,[switch]$BrowserTest,[switch]$WithAlerts,[string]$PgBin = 'C:\Program Files\PostgreSQL\18\bin')
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
if (!(Test-Path "$PgBin\initdb.exe")) { throw 'Pass -PgBin with the path to PostgreSQL 14+ bin' }
function Confirm-Exit([int]$Expected = 0) {
    if ($LASTEXITCODE -ne $Expected) { throw "Expected exit $Expected, got $LASTEXITCODE" }
}
function Get-FreePort {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
    try { $listener.Start(); return $listener.LocalEndpoint.Port } finally { $listener.Stop() }
}
$port = Get-FreePort
$apiPort = Get-FreePort
$work = Join-Path ([IO.Path]::GetTempPath()) ("schemasync-" + [guid]::NewGuid().ToString('N'))
New-Item -Type Directory -Path $work | Out-Null
$cluster = Join-Path $work 'pg'
$pgctl = Join-Path $PgBin 'pg_ctl.exe'
$started = $false
$server = $null
$previous = @{}
foreach ($key in 'POSTGRES_PASSWORD','SCHEMASYNC_CONFIG','MIN_QUIET_WINDOW','DATABASE_URL','SCHEMASYNC_TOKEN','SCHEMASYNC_URL','SCHEMASYNC_ADDR','DRILL_SECRET','SOURCE_DATABASE_URL','PGPASSWORD','SS_DRILL_DUMP','SCHEMASYNC_STREAM_TOKEN','SCHEMASYNC_INGEST_ADDR') {
    $previous[$key] = [Environment]::GetEnvironmentVariable($key)
}
try {
    $env:POSTGRES_PASSWORD = [guid]::NewGuid().ToString('N')
    $env:SS_DRILL_DUMP = $null
    $env:SCHEMASYNC_CONFIG = $null
    $env:MIN_QUIET_WINDOW = '336h'
    $env:SCHEMASYNC_TOKEN = [guid]::NewGuid().ToString('N')
    $env:SCHEMASYNC_ADDR = "127.0.0.1:$apiPort"
    $env:SCHEMASYNC_URL = "http://$env:SCHEMASYNC_ADDR"
    $env:DATABASE_URL = "postgres://schemasync:$($env:POSTGRES_PASSWORD)@127.0.0.1:$port/postgres?sslmode=disable&pool_max_conns=4"
    go build -o "$work\ss.exe" ./cmd/ss
    Confirm-Exit
    go build -o "$work\ssd.exe" ./cmd/ssd
    Confirm-Exit
    go build -o "$work\sscollect.exe" ./cmd/sscollect
    Confirm-Exit
    go build -o "$work\ssingest.exe" ./cmd/ssingest
    Confirm-Exit
    $env:POSTGRES_PASSWORD | Set-Content -Encoding ascii "$work\pw"
    & "$PgBin\initdb.exe" -D $cluster -U schemasync -A scram-sha-256 "--pwfile=$work\pw" --locale=C -E UTF8 --no-sync
    Confirm-Exit
    & $pgctl -D $cluster -l "$work\postgres.log" -o "-h 127.0.0.1 -p $port" -w start
    Confirm-Exit
    $started = $true
    if (!$Dashboard) {
    go vet ./...
    Confirm-Exit
    go test -v -p 4 -tags=integration -count=1 -cover ./...
    Confirm-Exit
    }
    & "$work\ss.exe" change list
    Confirm-Exit
    $admin = $env:DATABASE_URL
    $env:PGPASSWORD = $env:POSTGRES_PASSWORD
    $env:DRILL_SECRET = [guid]::NewGuid().ToString('N')
    $psqlArgs = @('-X','-qAt','-v','ON_ERROR_STOP=1','-h','127.0.0.1','-p',$port,'-U','schemasync','-d','postgres')
    @"
\getenv secret DRILL_SECRET
CREATE USER ss_operator PASSWORD :'secret';
CREATE USER ss_approver PASSWORD :'secret';
CREATE USER ss_observer PASSWORD :'secret';
CREATE USER ss_ingest PASSWORD :'secret';
CREATE USER ss_reader PASSWORD :'secret';
CREATE USER ss_writer PASSWORD :'secret';
CREATE ROLE legacy_app;
"@ | & "$PgBin\psql.exe" @psqlArgs
    Confirm-Exit
    & "$PgBin\psql.exe" @psqlArgs -v operator_login=ss_operator -v approver_login=ss_approver -v gate_login=ss_reader -v ingest_login=ss_ingest -v collector_login=ss_writer -f ops/grants.sql
    Confirm-Exit
    if ($Dashboard -or $BrowserTest) {
        . "$PSScriptRoot\dashboard.ps1"
        if ($Dashboard) { return }
    }
    $env:DATABASE_URL = "postgres://ss_reader:$($env:DRILL_SECRET)@127.0.0.1:$port/postgres?sslmode=disable&pool_max_conns=4"
    $server = Start-Process -FilePath "$work\ssd.exe" -WindowStyle Hidden -PassThru -RedirectStandardError "$work\server.log"
    $env:DATABASE_URL = $admin
    for ($i=0; $i -lt 50; $i++) {
        if ($server.HasExited) { throw (Get-Content "$work\server.log" -Raw) }
        try { Invoke-WebRequest "$env:SCHEMASYNC_URL/healthz" -TimeoutSec 1 | Out-Null; break }
        catch { Start-Sleep -Milliseconds 200 }
    }
    $ss = "$work\ss.exe"
    $asset = 'pg://demo/public.orders.old_id'
    & $ss change create --id DEMO --asset $asset --from old_id --to new_id
    Confirm-Exit
    "consumer: billing`nowner: payments`nuses:`n  - asset: $asset`n    access: read" | Set-Content "$work\schemasync.yaml"
    & $ss manifest scan --change DEMO --dir $work
    Confirm-Exit
    & $ss gate DEMO
    Confirm-Exit 1
    & $ss gate --warn DEMO
    Confirm-Exit
    & $ss consumer status --change DEMO --name billing --status migrated
    Confirm-Exit
    & $ss manifest scan --change DEMO --dir $work
    Confirm-Exit
    & $ss change show DEMO
    Confirm-Exit
    & $ss gate DEMO
    Confirm-Exit 1
    $now = [DateTime]::UtcNow.AddSeconds(-1)
    $report = @{asset=$asset;start=$now.AddDays(-15).ToString('o');end=$now.ToString('o');hits=@()}
    $report | ConvertTo-Json -Depth 4 | & $ss evidence import
    Confirm-Exit
    & $ss gate DEMO
    Confirm-Exit
    & $ss gate --quiet 1h DEMO
    Confirm-Exit 2
    $report.hits = @(@{consumer='billing';seen_at=$now.AddHours(-1).ToString('o');query_id='q1'})
    $report | ConvertTo-Json -Depth 4 | & $ss evidence import
    Confirm-Exit
    & $ss gate DEMO
    Confirm-Exit 1
    . "$PSScriptRoot\drill.ps1"
    Write-Host 'All checks passed, including expected gate failures.'
} finally {
    if ($server -and !$server.HasExited) { $server.Kill(); $server.WaitForExit() }
    if ($started) { & $pgctl -D $cluster -m fast -w stop; $started = $LASTEXITCODE -ne 0 }
    foreach ($key in $previous.Keys) { [Environment]::SetEnvironmentVariable($key,$previous[$key]) }
    $target = (Resolve-Path -LiteralPath $work).Path
    if (!$started -and ([IO.Path]::GetDirectoryName($target) -eq [IO.Path]::GetTempPath().TrimEnd('\')) -and ([IO.Path]::GetFileName($target) -match '^schemasync-[0-9a-f]{32}$')) {
        Remove-Item -LiteralPath $target -Recurse -Force
    }
}
