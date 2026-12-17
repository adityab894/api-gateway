# SchemaSync

## Web dashboard

Start a temporary Windows demo with `pwsh -NoProfile -File .\scripts\check.ps1 -Dashboard`. At the prompt type `viewer`, `operator` or `approver` to copy a demo key. Paste it at [localhost:3000](http://127.0.0.1:3000). Type `q` in PowerShell to shut down. See [dashboard setup and Vercel deployment](ops/dashboard.md) for persistent data, access keys, environment variables and verification.

See [live telemetry, alerting and encrypted recovery](ops/production.md). Run `pwsh -NoProfile -File .\scripts\check.ps1 -WithAlerts` to include the local Prometheus and Alertmanager drill.

Read the [deployment and recovery guide](ops/README.md) before upgrading. Existing self-declared waivers and exemptions require reapproval. Use the current binaries in bin.

SchemaSync tracks who still depends on a database column, API field or event field. Use its gate before removing an old asset. It stores migration decisions and evidence. Your deployment system performs the actual change.

## Run the full demo on Windows

Use PowerShell 7, Go 1.25+ and PostgreSQL 14+ binaries. From the repository root run

```powershell
pwsh -NoProfile -File .\scripts\check.ps1
```

The script defaults to PostgreSQL 18. For another installation append `-PgBin 'C:\Program Files\PostgreSQL\17\bin'`. It creates a disposable password-protected cluster on loopback, builds the services, runs vet and integration tests, then exercises the CLI against the server. It stops the processes and removes its temporary directory. It does not use your existing database. No Docker or running PostgreSQL service is required.

Expected results in order

1. A pending consumer blocks the gate. Warning mode prints the same failure and exits successfully.
2. Marking the consumer migrated and scanning again preserves progress. Missing monitoring still blocks the gate.
3. A synthetic, complete, quiet report allows the gate to pass.
4. A caller asking for one hour gets an HTTP 400 and exit 2 because the minimum is 14 days.
5. A reference from the migrated service blocks the gate again. The script also verifies separate role identities, real counter collection, readiness, metrics, concurrent gate decisions and backup recovery. Look for **All checks passed**.

## Run a persistent local instance

Start Docker Desktop with Linux containers. This example uses a dedicated Compose project, port 55432 for PostgreSQL and port 8787 for the API. Use a fresh project name for an independent database. Keep the password in a password manager for subsequent sessions. Changing the environment does not reset an existing database password.

```powershell
$env:POSTGRES_PASSWORD = [guid]::NewGuid().ToString('N')
$env:SCHEMASYNC_TOKEN = [guid]::NewGuid().ToString('N')
$env:DATABASE_URL = "postgres://schemasync:$($env:POSTGRES_PASSWORD)@127.0.0.1:55432/schemasync?sslmode=disable"
$env:SCHEMASYNC_URL = 'http://127.0.0.1:8787'
$env:MIN_QUIET_WINDOW = '336h'
docker compose -p schemasync-local up -d --wait
go build -o .\bin\ss.exe ./cmd/ss
go build -o .\bin\ssd.exe ./cmd/ssd
.\bin\ss.exe change list
$server = Start-Process .\bin\ssd.exe -WindowStyle Hidden -PassThru
Start-Sleep -Seconds 2
(Invoke-WebRequest "$env:SCHEMASYNC_URL/healthz").StatusCode
```

Expect HTTP 204 for liveness. The first admin command runs embedded forward migrations. Back up an existing registry first. For native PostgreSQL skip Compose and point DATABASE_URL at a dedicated registry database.

### Try a change

```powershell
$ss = '.\bin\ss.exe'
& $ss change create --id CHG-42 --asset pg://orders/public.orders.old_id --from old_id --to new_id
& $ss consumer add --change CHG-42 --name billing --owner payments
& $ss change show CHG-42
& $ss gate CHG-42
$LASTEXITCODE
& $ss consumer status --change CHG-42 --name billing --status migrated
& $ss gate --quiet 480h CHG-42
```

Both checks should block until monitoring is available. Use a new change ID to repeat. Registration refreshes owner and repository only. Use `consumer status` for transitions. Use a personal PostgreSQL login with the approver role for waived and exempt statuses. The server records the authenticated login. To discover dependencies, put this in a consumer repository as `schemasync.yaml` and run `ss manifest scan --change CHG-42 --dir PATH`.

```yaml
consumer: billing
owner: payments
uses:
  - asset: pg://orders/public.orders.old_id
    access: read
```

### Supply real monitoring evidence

For API and event assets use [authenticated live streams](ops/production.md). Manual imports cannot grant coverage for those assets.

For manual PostgreSQL coverage, a trusted external aggregator must report **all** references from every relevant source, including unknown callers. Run `Get-Content -Raw report.json | & $ss evidence import` with registry write access. Example of a historical report that blocks a migrated consumer

```json
{
  "asset": "pg://orders/public.orders.old_id",
  "start": "2026-01-01T00:00:00Z",
  "end": "2026-01-01T00:05:00Z",
  "hits": [
    {"consumer": "billing", "query_id": "q123", "seen_at": "2026-01-01T00:03:00Z"}
  ]
}
```

Use RFC 3339 timestamps, at most microsecond precision, and overlapping or exactly adjoining inclusive intervals. Use an empty consumer for unattributed hits. Only send identifiers, never SQL, bind values or row data. Use an explicit empty hits array only after verifying zero references. Reports must be under 8 MiB. Replays merge coverage but can duplicate hit records. Keep the latest completed interval within 60 seconds of database time. The result is as of that interval's end. There is up to one minute of observation lag. Treat collector outages as gaps. For instrumented PostgreSQL assets, [sscollect](ops/README.md) can maintain coverage automatically.

### Stop and restart

```powershell
Stop-Process -Id $server.Id
docker compose -p schemasync-local stop
```

Use `docker compose -p schemasync-local start` and the same environment variables to restart, then launch ssd again. Avoid deleting the database volume.

## Deployment and checks

- Run `ss change list` with a migration-capable registry owner before deploying the server. Admin CLI commands also check migrations. Restrict that credential to trusted operators and the importer. Use a separate read-only role for ssd with schema usage and SELECT on changes, change_consumers, evidence, counter_state, monitoring and ss_stream_coverage.
- The server binds to `127.0.0.1:8787` by default. Override with `SCHEMASYNC_ADDR=127.0.0.1:PORT`. Terminate HTTPS at a local reverse proxy for remote access. Restrict access, rate limit, redact authorization headers and rotate the shared high-entropy token by restarting the service. Use verified TLS for remote PostgreSQL.
- Give CI only a trusted `SCHEMASYNC_URL` and `SCHEMASYNC_TOKEN`. Protect the workflow, endpoint and requested change ID from untrusted overrides. Run `ss gate CHG-42` and propagate its exit status. Exit 0 allows, 1 blocks and 2 signals an error. Put flags before the ID. Use `--warn` only for advisory checks because it masks failures and errors.
- The server reads MIN_QUIET_WINDOW (default 336h) or min_quiet_window from a YAML file selected by SCHEMASYNC_CONFIG. Database credentials come from DATABASE_URL. A client can increase the window. The gate rejects an empty registry, pending consumers, unnamed exemptions, incomplete monitoring, or recent references by migrated, unknown or unattributed consumers.
- Before production, validate telemetry completeness against your source, control who can approve waivers, test restore procedures, monitor report lag and error rates, and capacity-test evidence volume. Status updates use database identity. Role provisioning, automated retention and deployment locking are external responsibilities. Recheck immediately before removal.

For manual verification use a dedicated disposable DATABASE_URL for integration tests. They write sample records.

```powershell
gofmt -l cmd internal telemetry
go mod verify
go vet ./...
go build ./...
go test -count=1 -cover ./...
go test -tags=integration -count=1 ./...
```

Formatting should print nothing. GitHub Actions also runs the race detector on Linux.
