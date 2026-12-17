# Operating SchemaSync

Use the [production guide](production.md) for source provisioning, API and event clients, monitoring and encrypted backups.

Run `pwsh -NoProfile -File .\scripts\check.ps1` from the repository root on Windows. It uses a disposable local PostgreSQL cluster. The integration suite writes test rows, so only run it against a dedicated test database. Keep binaries, credentials and dumps outside version control. Use Go 1.25 or newer.

## Upgrade and identity

Back up first. Use a dedicated registry database with the public schema. Run `ss change list` with the migration owner's DATABASE_URL. Migration 003 intentionally returns legacy waived and exempt entries to notified because their approver was self-declared. Review the audit events and have each exception approved again. Upgrade all CLI and server instances together. Retire old clients and revoke their write credentials.

Provision separate PostgreSQL logins through your normal identity system. Examples below assume the named logins already exist. Require individual authentication with TLS and protect the migration owner. Do not give ordinary users table writes, schema creation, superuser, role management or owner membership.

```sql
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO release_operator,reviewer,gate_reader,counter_writer;
GRANT EXECUTE ON FUNCTION public.ss_status(text,text,text) TO release_operator,reviewer;
INSERT INTO registry_roles(principal,permission)
VALUES ('release_operator','operator'),('reviewer','approver');
GRANT SELECT ON changes,change_consumers,evidence,monitoring,counter_state,ss_stream_coverage TO gate_reader;
GRANT SELECT,INSERT,UPDATE ON counter_state TO counter_writer;
GRANT INSERT ON evidence TO counter_writer;
GRANT USAGE ON SEQUENCE evidence_id_seq TO counter_writer;
DELETE FROM registry_roles WHERE principal=session_user;
```

The last statement removes both bootstrap permissions from the migration login. Database owners remain trusted administrators. Keep that credential off CI and workstations. Provisioning, change creation, manifest scans and manual report import use the administrative CLI. Use the read-only gate_reader URL for ssd. A person running `ss consumer status` supplies their own login through DATABASE_URL. The function uses session_user, checks the role and records the transition and authenticated actor atomically. Operators may mark migrations complete. Only approvers may set waived or exempt. Remove role mappings before retiring or reusing a login. Do not use shared connection-pool identities. The gate bearer token authorizes reads only.

## Live PostgreSQL collection

The collector reads a monotonic access counter. It does not sample pg_stat_activity or inspect query text. Adapt [source.sql](source.sql) on the **source** primary with a dedicated owner. It defines one bigint wrapper, a noncycling sequence and a view. Replace the URN and generation, and require every covered access path to use the wrapper. An example for a legacy read column follows.

```sql
CREATE VIEW public.legacy_orders AS
SELECT public.observe_old_id(old_id) AS old_id FROM public.orders;
GRANT EXECUTE ON FUNCTION public.observe_old_id(bigint) TO legacy_app;
GRANT SELECT ON public.legacy_orders TO legacy_app;
REVOKE ALL ON public.orders FROM legacy_app;
GRANT USAGE ON SCHEMA public TO source_reader;
GRANT SELECT ON public.schemasync_counters TO source_reader;
```

Verify effective permissions including inherited grants. The source_reader login must have only read access to the counter view. The application needs a writable primary because nextval cannot execute on a replica or in a read-only transaction. An increment survives rollback. A projected expression may not execute for empty results or queries that omit the column. A wrapper counts evaluated values, not every syntactic dependency. Include writes, alternate paths and other databases in the same authoritative counter before enabling this mode. Do not certify coverage where this cannot be guaranteed. Use authenticated streams for API and event fields.

Set SOURCE_DATABASE_URL to the restricted source login and DATABASE_URL to the counter_writer registry login. Run one supervised collector per asset.

```powershell
go build -o .\bin\sscollect.exe ./cmd/sscollect
.\bin\sscollect.exe -asset pg://demo/public.orders.old_id -interval 15s
```

Use `-once` for diagnostics. The first sample starts a new quiet window. A counter delta adds an unattributed reference. A gap over 60 seconds, counter decrease or generation change starts coverage over. Change the generation after a source restore, failover or instrumentation change. Keep CACHE 1 and NO CYCLE. A counter takes precedence over historical report coverage permanently once sampled. Manual evidence can still block. Never enable counter mode for partial coverage. A decision reflects the latest completed sample with up to 60 seconds of lag. Freeze incompatible changes and recheck before dropping an asset.

## Monitoring and load

- GET /healthz checks process liveness. GET /readyz checks registry SQL access. Expect 204 on success and 503 on a readiness failure.
- Scrape GET /metrics every 15 seconds with the gate bearer token and job name schemasync. Protect monitoring endpoints behind your TLS reverse proxy. Load [alerts.yml](alerts.yml) as a Prometheus rule file and route notifications through your Alertmanager. Test delivery before deployment. The stale gauge counts distinct registered assets with no recent sample, including historical changes.
- Gate concurrency is limited to 32 per process. Overload returns 503. The integration load test runs 8 workers with 20 requests per worker in each of two phases (320 requests total). It checks every decision, prints p95 and throughput, and uses 1,000 references in the blocking phase. Repeat on target hardware with representative data before setting SLOs.
- Run `go test -race -count=1 ./...` with a compatible Go C compiler. Run `go test -v -tags=integration -count=1 ./cmd/ssd -run TestConcurrentGate` on an isolated database.

### Windows race check

On Windows x64 with an incompatible MinGW, run `pwsh -NoProfile -File .\scripts\race.ps1`. This workspace already contains Zig under the ignored bin directory. For a new checkout first run `python -m pip install --only-binary=:all: --no-deps --target bin/zig-toolchain ziglang==0.13.0`. The script builds a Windows synchronization import library for Go's race runtime without changing the application or system compiler.

## Backup and recovery

Use the PostgreSQL client tools with PGHOST, PGPORT, PGUSER, PGDATABASE and PGPASSFILE or PGPASSWORD set securely. Store encrypted backups off host with access controls and retention. Use a fresh path per dump. Provision the same trusted roles separately before a cross-cluster restore. This example uses a separate recovery database.

```powershell
pg_dump -Fc -f registry.dump
if ($LASTEXITCODE) { throw 'Backup failed' }
createdb registry_recovery
if ($LASTEXITCODE) { throw 'Use a fresh recovery database' }
pg_restore --exit-on-error --single-transaction -d registry_recovery registry.dump
if ($LASTEXITCODE) { throw 'Restore failed' }
```

Keep deployments paused. Compare the restored inventory, grants and audit events with the backup snapshot. Point an isolated server at the recovery database. Reconcile post-backup writes and invalidate uncertain telemetry before reopening the gate. Rotate source generations, collect fresh evidence and verify blocked and passing cases before cutover. Keep the previous database available for rollback. The local drill compares all ten registry tables on a quiescent dataset in a fresh database on the same cluster. It does not verify off-site recovery, cluster roles, continuous archiving or real recovery objectives.
