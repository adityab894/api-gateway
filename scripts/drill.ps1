# Called only by check.ps1 against its private temporary PostgreSQL cluster.
function Invoke-RegistrySQL([string]$Statement, [string]$Database='postgres') {
    $output = $Statement | & "$PgBin\psql.exe" -X -qAt -v ON_ERROR_STOP=1 -h 127.0.0.1 -p $port -U schemasync -d $Database
    Confirm-Exit
    return $output
}
$env:DATABASE_URL = "postgres://ss_operator:$($env:DRILL_SECRET)@127.0.0.1:$port/postgres?sslmode=disable"
& $ss consumer status --change DEMO --name billing --status waived
Confirm-Exit 2
& $ss consumer status --change DEMO --name billing --status migrated
Confirm-Exit
$env:DATABASE_URL = "postgres://ss_approver:$($env:DRILL_SECRET)@127.0.0.1:$port/postgres?sslmode=disable"
& $ss consumer status --change DEMO --name billing --status migrated
Confirm-Exit 2
& $ss consumer status --change DEMO --name billing --status waived
Confirm-Exit
$env:DATABASE_URL = $admin
$identity = Invoke-RegistrySQL "SELECT approver FROM change_consumers WHERE change_id='DEMO' AND status='waived'"
if ($identity -ne 'ss_approver') { throw 'Incorrect approver' }
if ((Invoke-RegistrySQL "SELECT actor FROM audit_events WHERE change_id='DEMO' ORDER BY id DESC LIMIT 1") -ne 'ss_approver') { throw 'Incorrect audit identity' }
Invoke-RegistrySQL (Get-Content -Raw .\ops\source.sql)
Invoke-RegistrySQL 'GRANT SELECT ON public.schemasync_counters TO ss_observer; CREATE TABLE public.orders(old_id bigint); INSERT INTO public.orders VALUES(42);'
Invoke-RegistrySQL (Get-Content -Raw .\ops\orders.sql)
$env:DATABASE_URL = "postgres://ss_writer:$($env:DRILL_SECRET)@127.0.0.1:$port/postgres?sslmode=disable"
$env:SOURCE_DATABASE_URL = "postgres://ss_observer:$($env:DRILL_SECRET)@127.0.0.1:$port/postgres?sslmode=disable"
& "$work\sscollect.exe" -asset $asset -once
Confirm-Exit
Invoke-RegistrySQL 'BEGIN; SET LOCAL ROLE legacy_app; SELECT old_id FROM public.legacy_orders; ROLLBACK;'
& "$work\sscollect.exe" -asset $asset -once
Confirm-Exit
if ((Invoke-RegistrySQL "SELECT count(*) FROM evidence WHERE asset_urn='pg://demo/public.orders.old_id' AND source='postgres-counter' AND consumer=''") -ne '1') { throw 'Missing rollback-safe counter hit' }
& $ss gate DEMO
Confirm-Exit 1
Invoke-RegistrySQL 'BEGIN; UPDATE public.orders SET old_id=1; ROLLBACK;'
& "$work\sscollect.exe" -asset $asset -once
Confirm-Exit
if ((Invoke-RegistrySQL "SELECT reading FROM counter_state WHERE asset_urn='pg://demo/public.orders.old_id'") -ne '2') { throw 'Missing read/write access' }
$env:DATABASE_URL = $admin
. "$PSScriptRoot\streams.ps1"
if ($WithAlerts) {
    python scripts/alert_drill.py
    Confirm-Exit
}
$headers = @{Authorization="Bearer $env:SCHEMASYNC_TOKEN"}
$metrics = (Invoke-WebRequest "$env:SCHEMASYNC_URL/metrics" -Headers $headers).Content
if ($metrics -notmatch 'schemasync_database_up 1' -or $metrics -notmatch 'schemasync_gate_total\{result="pass"\} [1-9]') { throw 'Metrics missing' }
if ((Invoke-WebRequest "$env:SCHEMASYNC_URL/readyz").StatusCode -ne 204) { throw 'Readiness failed' }
Write-Host 'Identity, live collection, readiness and metrics passed.'
$dump = "$work\registry.dump"
& "$PgBin\pg_dump.exe" -h 127.0.0.1 -p $port -U schemasync -d postgres -Fc -f $dump
Confirm-Exit
$env:SS_DRILL_DUMP = $dump
go test -count=1 -run TestEncryptedTransfer ./cmd/ssbackup
Confirm-Exit
$env:SS_DRILL_DUMP = $null
Invoke-RegistrySQL 'CREATE DATABASE drill_restore' 
& "$PgBin\pg_restore.exe" --exit-on-error --single-transaction -h 127.0.0.1 -p $port -U schemasync -d drill_restore "$dump.verified"
Confirm-Exit
$fingerprint = @'
SELECT md5(string_agg(row_text, '|' ORDER BY row_text)) FROM (
 SELECT to_jsonb(t)::text row_text FROM changes t UNION ALL
 SELECT to_jsonb(t)::text FROM change_consumers t UNION ALL
 SELECT to_jsonb(t)::text FROM audit_events t UNION ALL
 SELECT to_jsonb(t)::text FROM evidence t UNION ALL
 SELECT to_jsonb(t)::text FROM monitoring t UNION ALL
 SELECT to_jsonb(t)::text FROM counter_state t UNION ALL
 SELECT to_jsonb(t)::text FROM registry_roles t UNION ALL
 SELECT to_jsonb(t)::text FROM schema_migrations t UNION ALL
 SELECT to_jsonb(t)::text FROM telemetry_streams t UNION ALL
 SELECT to_jsonb(t)::text FROM api_tokens t
) registry
'@
$original = Invoke-RegistrySQL $fingerprint
if (!$original -or $original -ne (Invoke-RegistrySQL $fingerprint 'drill_restore')) { throw 'Restore differs from original' }
$env:DATABASE_URL = $admin.Replace('/postgres?', '/drill_restore?')
& $ss change show DEMO
Confirm-Exit
$env:DATABASE_URL = $admin
Write-Host 'Backup restored into a new database. All ten registry tables match.'
