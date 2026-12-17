# Invoked by check.ps1 after initializing its private temporary cluster.
$ErrorActionPreference = 'Stop'
$web = $null
$old = @{}
foreach ($var in 'DASHBOARD_USERS','INGEST_DATABASE_URL','PORT','SS_LISTEN_ALL','VERCEL','TEST_VIEWER','TEST_OPERATOR','TEST_APPROVER','SS_TEST_SHOTS') {
    $old[$var] = [Environment]::GetEnvironmentVariable($var)
}
try {
    go build -o "$work\dashboard.exe" ./cmd/api
    Confirm-Exit
    @"
INSERT INTO changes(id,asset_urn,old_target,new_target,phase,created_at) VALUES
 ('EVT-102','event://billing/payment.v1','payment.v1','payment.v2','migrate',now()+interval '1 second'),
 ('API-109','api://orders/v1/customer_id','customer_id','buyer_id','migrate',now()+interval '2 seconds');
INSERT INTO change_consumers(change_id,consumer_name,owner,status)
 SELECT 'API-109',name,team,state FROM (VALUES
 ('billing-service','Payments','migrating'),('checkout-api','Commerce','migrated'),
 ('customer-index','Search','migrated'),('dispatch-worker','Fulfilment','notified'),
 ('invoice-api','Finance','migrated'),('notifications','Messaging','migrated'),
 ('order-history','Commerce','migrated'),('returns-worker','Support','acknowledged')) t(name,team,state);
INSERT INTO change_consumers(change_id,consumer_name,owner,status)
 VALUES('EVT-102','ledger-worker','Finance','migrated');
INSERT INTO evidence(asset_urn,consumer,source,seen_at)
 SELECT 'api://orders/v1/customer_id','billing-service','api:checkout-east',now()-(n*interval '1 hour')-interval '10 minutes'
 FROM generate_series(0,23) n CROSS JOIN LATERAL generate_series(1,1+(n*7)%13+n/3) i;
INSERT INTO telemetry_streams(asset_urn,source_name,consumer,token_hash,continuous_since,sampled_at)
 VALUES('api://orders/v1/customer_id','checkout-east','billing-service',sha256(gen_random_uuid()::text::bytea),now()-interval '15 days',now()),
 ('event://billing/payment.v1','ledger','ledger-worker',sha256(gen_random_uuid()::text::bytea),now()-interval '15 days',now());
INSERT INTO audit_events(change_id,actor,action,after_state)
 SELECT change_id,'demo-seed','consumer.register:'||consumer_name,status FROM change_consumers WHERE change_id IN ('API-109','EVT-102');
"@ | & "$PgBin\psql.exe" @psqlArgs
    Confirm-Exit
    $env:DATABASE_URL = "postgres://ss_reader:$($env:DRILL_SECRET)@127.0.0.1:$port/postgres?sslmode=disable&pool_max_conns=4"
    $env:INGEST_DATABASE_URL = $env:DATABASE_URL.Replace('ss_reader:', 'ss_ingest:')
    $env:VERCEL = $null
    $env:SS_LISTEN_ALL = $null
    $env:PORT = if ($Dashboard) { '3000' } else { Get-FreePort }
    $keys = @{}
    $accounts = foreach ($role in 'viewer','operator','approver') {
        $keys[$role] = [guid]::NewGuid().ToString('N')
        $hash = [Security.Cryptography.SHA256]::HashData([Text.Encoding]::UTF8.GetBytes($keys[$role]))
        $entry = @{name="Demo $role";role=$role;sha256=[Convert]::ToHexString($hash)}
        if ($role -ne 'viewer') { $entry.database_url = $env:DATABASE_URL.Replace('ss_reader:',"ss_${role}:") }
        $entry
    }
    $env:DASHBOARD_USERS = ConvertTo-Json -InputObject @($accounts) -Compress
    $web = Start-Process "$work\dashboard.exe" -WindowStyle Hidden -PassThru -RedirectStandardError "$work\dashboard.log"
    $url = "http://127.0.0.1:$env:PORT"
    $ready = $false
    for ($n=0; $n -lt 40; $n++) {
        if ($web.HasExited) { throw (Get-Content "$work\dashboard.log" -Raw) }
        try {
            $ready = (Invoke-WebRequest "$url/readyz" -NoProxy -TimeoutSec 2).StatusCode -eq 204
            if ($ready) { break }
        } catch { Start-Sleep -Milliseconds 250 }
    }
    if (!$ready -or $web.HasExited) { throw 'Dashboard did not start. Check port availability.' }
    if ($BrowserTest) {
        $env:TEST_VIEWER = $keys.viewer
        $env:TEST_OPERATOR = $keys.operator
        $env:TEST_APPROVER = $keys.approver
        $env:SS_TEST_SHOTS = (Resolve-Path .\bin).Path
        node .\scripts\browser.cjs
        Confirm-Exit
    }
    if ($Dashboard -and !$BrowserTest) {
        Write-Host "Demo at $url. Seeded checkpoints expire after 60 seconds."
        do {
            $choice = Read-Host 'Enter viewer, operator or approver to copy that temporary demo key, or q to quit'
            if ($keys.ContainsKey($choice)) { Set-Clipboard -Value $keys[$choice]; Write-Host 'Demo key copied. Paste it on the sign-in page.' }
        } until ($choice -eq 'q')
    }
} finally {
    if ($web -and !$web.HasExited) { $web.Kill(); $web.WaitForExit() }
    foreach ($var in $old.Keys) { [Environment]::SetEnvironmentVariable($var,$old[$var]) }
    $env:DATABASE_URL = $admin
}
