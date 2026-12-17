# Deployment and acceptance checks

Run `go build -o bin/ ./cmd/...` with Go 1.25+ from the root. Use the new binaries under bin. Before applying migrations, back up the registry, review [the upgrade procedure](README.md) and stop old clients. As the owner, run `ss change list` to apply migrations. The public schema must be controlled by the registry owner.

## Identities

Create separate PostgreSQL logins through your identity provider. Use a dedicated database, verified TLS, no elevated memberships and no schema creation permissions. Adapt this example to the names of the pre-created logins. psql uses PGHOST, PGDATABASE and PGUSER.

```powershell
psql -X -v ON_ERROR_STOP=1 -v operator_login=release_operator -v approver_login=reviewer -v gate_login=gate_reader -v ingest_login=stream_receiver -v collector_login=counter_writer -f ops/grants.sql
```

Review existing grants separately. The script only adds narrowly scoped privileges and revokes public schema creation. Remove the bootstrap registry_roles assignments from the migration owner once personal identities work. Use the admin login for provisioning, gate_reader for ssd, stream_receiver for ssingest, and counter_writer for sscollect. Each receives its own DATABASE_URL in a separate service environment. Give the collector an additional SOURCE_DATABASE_URL with only SELECT on the counter view.

## Database access coverage

Adapt [source.sql](source.sql) and [orders.sql](orders.sql) in a staging copy of the source database. The example expects orders(old_id bigint) and an existing legacy_app role. Restrict direct base-table reads and require the protected view. Statement triggers count inserts, deletes, truncation and updates targeting old_id even when rolled back. Some operations block conservatively. A view projection does not observe expressions the planner skips. Check every role, alternative view, function, replica, ETL worker and write path before claiming coverage. Never run sample SQL unchanged on unrelated production tables. Follow [collector operations](README.md) for generation resets and polling.

## API and event sources

Migration 004 requires live coverage for lowercase api:// and event:// URNs. Manual imports can add blocking evidence but cannot satisfy their coverage. Reconcile the list of required sources with the actual fleet before gate enforcement. The registry cannot discover uninstrumented callers.

1. Use the exact same asset URN for change creation, manifests and source configuration. Give every independently monitored path its own random token with at least 32 random characters. Deliver via a secret manager as SCHEMASYNC_STREAM_TOKEN. Never reuse the gate token.
2. As the registry administrator, run the corresponding command below with a different token loaded for each call. Omit --consumer on gateways shared across users. The receiver assigns a fixed identity from registration, never from the request.
3. Start ssingest with its own restricted DATABASE_URL. It listens on 127.0.0.1:8788 by default, configurable with SCHEMASYNC_INGEST_ADDR. Use a local HTTPS reverse proxy with request limits and redacted authorization headers for remote producers.
4. Instrument all relevant routes and handlers. Keep heartbeats running only while the instrumented path is healthy. Give each independent instance or partition its own source unless a supervisor can attest coverage for the entire group.

```powershell
.\bin\ss.exe stream --asset api://orders/v1/old_id --source gateway-east
.\bin\ss.exe stream --asset event://orders/created/old_id --source billing-east --consumer billing
.\bin\ssingest.exe
```

Use the Go package schemasync/telemetry. Construct one client per source with telemetry.New(endpoint, kind, token), checking the error. The endpoint is the receiver base URL, kind is api or event. Call client.Run(ctx, healthy) under supervision. It sends an immediate heartbeat and repeats every 15 seconds. On failure it returns an error. Stop the worker or retry under supervision. Access calls alone never create coverage.

```go
// Protect a route that still uses the old field.
mux.Handle("GET /v1/orders", apiClient.Middleware(legacyHandler))

// Acknowledge a broker message only after this succeeds.
err := eventClient.Event(ctx, func(ctx context.Context) error {
    return handleLegacyEvent(ctx, message)
})
if err != nil {
    return err
}
```

For field-level tracking, call client.Access(ctx) only on the branch reading or emitting that field, before doing the work. Stop on errors. Middleware counts every invocation. Conservative duplicates from retries are possible. There is no broker-specific offset management.

Other languages can send an empty authenticated POST to /v1/api/heartbeat, /v1/api/access, /v1/event/heartbeat or /v1/event/access. Use Authorization Bearer with the source token. Expect HTTP 204. Treat every other response as failure. No request bodies, query parameters, raw events or message contents are accepted. The registry stores a SHA-256 token digest. Revoking with `ss stream --asset URN --source NAME --disable` blocks that asset. Reconfiguring with a new token or changed consumer restarts that source's quiet window. A gap over 60 seconds also restarts coverage. All sources must cover the requested interval ending at their oldest shared checkpoint.

## Alerting

Deploy [prometheus.yml](prometheus.yml), [alerts.yml](alerts.yml) and [alertmanager.yml](alertmanager.yml) together. The example assumes same-host loopback services and a secure secret mount. Supply the read token at /run/secrets/gate_token and the on-call receiver's HTTPS URL at /run/secrets/alert_webhook. Restrict file permissions to each service. Bind the monitoring services to loopback or a protected network. Validate using promtool check config and amtool check-config. Configure retention and alert routing with the operations team. Verify a real page and resolution with authorization before launch.

On Windows, the full drill uses Python 3 and pinned Windows x64 Prometheus 3.5.0 and Alertmanager 0.28.1 under bin. Install the verified test tools once using scripts/monitor-tools.ps1 if missing. Run `pwsh -NoProfile -File .\scripts\check.ps1 -WithAlerts` directly. The drill uses temporary ports and shorter scrape and grouping intervals. It intentionally queries a nonexistent change and expects a firing SchemaSyncGateErrors webhook on loopback. No external messages are sent.

## Encrypted off-site backup

Use a new, immutable object path per backup. The destination must support signed HTTPS PUT with If-None-Match * and signed GET. Deny overwrites and deletes at the provider, enable object lock and maintain a separately administered retention policy. Obtain time-limited URLs from the storage provider. Keep keys and object digests in separate trusted storage. Set SS_BACKUP_KEY to a base64-encoded random 32-byte secret from your key manager and SS_BACKUP_URL to the signed URL. Use a secure, encrypted local staging directory, never a synced project folder. Configure PostgreSQL's PGHOST, PGDATABASE, PGUSER, PGPORT, PGSSLMODE and secure password provider. The example uses the already installed PostgreSQL Windows tools.

```powershell
$digest = .\scripts\offsite.ps1 -Mode backup -StagingDirectory D:\ProtectedStaging
# Store the digest and object identifier separately. Switch to the signed GET URL and recovery host.
$env:SS_BACKUP_DIGEST = $digest
.\scripts\offsite.ps1 -Mode restore -StagingDirectory D:\ProtectedStaging -RecoveryDatabase recovery_drill
```

The executable uses a random per-file salt, HMAC-SHA256 key derivation and AES-256-GCM chunks with an authenticated terminator. The expected ciphertext checksum is required for download. The wrapper uses pg_dump and a single-transaction pg_restore into a newly created database. Provision trusted roles before recovery. Revoke obsolete telemetry credentials, invalidate uncertain coverage, replay missing changes and verify permissions and gate outcomes before use. Schedule the wrapper with your deployment scheduler and fresh signed URLs. Alert on missed backups, verify a separate-site recovery and measure recovery time and data loss against the deployment objectives. Local tests use an isolated TLS object endpoint, real PostgreSQL data and a separate database on the same test cluster.
