# Exercise the real ingestion binary with a login restricted to the ingestion function.
$ingestPort = Get-FreePort
$env:SCHEMASYNC_INGEST_ADDR = "127.0.0.1:$ingestPort"
$env:DATABASE_URL = "postgres://ss_ingest:$($env:DRILL_SECRET)@127.0.0.1:$port/postgres?sslmode=disable"
$ingester = Start-Process "$work\ssingest.exe" -WindowStyle Hidden -PassThru -RedirectStandardError "$work\ingest.log"
$env:DATABASE_URL = $admin
try {
    $ready = $false
    for ($attempt=0; $attempt -lt 30; $attempt++) {
        if ($ingester.HasExited) { throw (Get-Content "$work\ingest.log" -Raw) }
        try {
            $ready = (Invoke-WebRequest "http://127.0.0.1:$ingestPort/healthz" -NoProxy -TimeoutSec 2).StatusCode -eq 204
            if ($ready) { break }
        } catch { Start-Sleep -Milliseconds 200 }
    }
    if (!$ready) { throw 'Ingest service did not become ready' }
    foreach ($kind in 'api','event') {
        $env:SCHEMASYNC_STREAM_TOKEN = [guid]::NewGuid().ToString('N')
        & $ss stream --asset "$kind`://orders/old_id" --source protected --consumer billing
        Confirm-Exit
        $auth = @{Authorization="Bearer $env:SCHEMASYNC_STREAM_TOKEN"}
        foreach ($action in 'heartbeat','access') {
            if ($ingester.HasExited) { throw (Get-Content "$work\ingest.log" -Raw) }
            $uri = "http://127.0.0.1:$ingestPort/v1/$kind/$action"
            $response = Invoke-WebRequest $uri -NoProxy -Method Post -Headers $auth -TimeoutSec 15
            if ($response.StatusCode -ne 204) { throw 'Signal rejected' }
        }
    }
    if ((Invoke-RegistrySQL "SELECT count(*) FROM evidence WHERE source IN ('api:protected','event:protected') AND consumer='billing'") -ne '2') { throw 'Missing streams' }
    Write-Host 'API and event signals verified under restricted login.'
} finally {
    if (!$ingester.HasExited) { $ingester.Kill(); $ingester.WaitForExit() }
    $env:SCHEMASYNC_STREAM_TOKEN = $null
}
