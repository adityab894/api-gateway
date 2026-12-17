# Run the SchemaSync dashboard

The dashboard, gate and optional ingest service share a single Go entrypoint in [cmd/api](../cmd/api/main.go). The web files are embedded in the Go binary. No frontend package manager or separate frontend deployment is needed. The original CLI, standalone servers and worker remain available.

## Try the temporary demo on Windows

Use PowerShell 7.2+, Go 1.25+ and PostgreSQL 14+ client and server binaries. Close any other service using port 3000. From the repository root run

```powershell
pwsh -NoProfile -File .\scripts\check.ps1 -Dashboard
```

The script defaults to PostgreSQL 18. For another version append `-PgBin 'C:\Program Files\PostgreSQL\17\bin'`. It builds the programs and starts a temporary cluster, leaving the installed database untouched. Wait for the role prompt. Type **viewer**, **operator** or **approver** and press Enter. The script copies the selected short-lived demo key to the clipboard. Open [the dashboard](http://127.0.0.1:3000) and paste the key. Sign out and choose a different role in the terminal to switch identities. Type **q** to stop and remove the demo database.

Try filtering Services for billing, open References and Gate decision, then switch changes using the selector. As operator mark a consumer migrated. As approver review a waiver or exemption in Approvals. Check Audit log to see the authenticated login. The example observations are synthetic. Seeded checkpoints expire after 60 seconds by design, so a previously passing change will block when samples stop.

## Prepare a persistent registry

Use a dedicated PostgreSQL 14+ database. Use TLS with certificate verification for remote connections. Keep the migration owner on a trusted workstation or release job. Back up existing data first, especially before upgrading from an older approval model.

```powershell
go build -o bin/ ./cmd/...
$env:DATABASE_URL = Read-Host 'Registry owner URL' -MaskInput
.\bin\ss.exe change list
```

The first admin command applies forward migrations. Provision the individual PostgreSQL users in [the production guide](production.md#identities), then apply [grants.sql](grants.sql). Reapply it on existing installations to grant audit reads. If you only need read access initially, the minimum dashboard reader grants are

```sql
GRANT USAGE ON SCHEMA public TO gate_reader;
GRANT SELECT ON changes, change_consumers, audit_events, evidence,
  monitoring, counter_state, ss_stream_coverage TO gate_reader;
```

Create an initial change and consumer using the owner connection, or skip this if the registry is already populated.

```powershell
.\bin\ss.exe change create --id API-001 --asset api://orders/v1/customer_id --from customer_id --to buyer_id
.\bin\ss.exe consumer add --change API-001 --name billing-service --owner payments
Remove-Item Env:DATABASE_URL
```

This example stays blocked until all consumers are cleared and the required sources cover the quiet window.

## Configure access

Use separate secrets per environment. Run the following in PowerShell 7.2+. Save each key in a password manager when you copy it. Never paste secrets in Git, command history, issue comments or client JavaScript.

```powershell
$env:DATABASE_URL = Read-Host 'Read-only registry URL' -MaskInput
$env:SCHEMASYNC_TOKEN = [Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
$env:MIN_QUIET_WINDOW = '336h'
$viewerKey = [Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
$hash = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Text.Encoding]::UTF8.GetBytes($viewerKey)))
$accounts = @(@{name='Registry viewer'; role='viewer'; sha256=$hash})
$env:DASHBOARD_USERS = ConvertTo-Json -InputObject $accounts -Compress
Set-Clipboard -Value $viewerKey
```

Use the **viewer key** to sign in. Only the digest goes into DASHBOARD_USERS. SCHEMASYNC_TOKEN is a different secret, used for gate and metrics clients. The dashboard keeps the key in tab memory until sign-out or page reload. The page refreshes every 15 seconds while visible, pausing during edits, filtering and older audit pages. The chart counts observations over 24 hours. Each selected asset shows its latest 50 observations. Audit history pages through 50 entries at a time.

To add an operator or approver repeat the following block for each person, modifying name and role. Every account needs a unique key, a unique display name and its own correctly permissioned PostgreSQL login. Use a connection that preserves session_user. Scope the credential to EXECUTE on ss_status. Never supply the owner connection. An operator records migrations and can return an exception to pending. An approver records waived and exempt statuses. The database checks the login's permissions on each write. Viewer accounts have no database_url.

```powershell
$personKey = [Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
$personHash = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Text.Encoding]::UTF8.GetBytes($personKey)))
$accounts += @{name='Release reviewer';role='approver';sha256=$personHash;database_url=(Read-Host 'Personal approver URL' -MaskInput)}
$env:DASHBOARD_USERS = ConvertTo-Json -InputObject $accounts -Compress
Set-Clipboard -Value $personKey
```

Deliver each key privately. Treat the entire account JSON as a secret. Remove a compromised key and restart or redeploy. Revoke its PostgreSQL privileges immediately and restrict access to older deployments. Keep the number of configured accounts within your host's environment limits. There is no external SSO. Use deployment protection and rate limiting for an internet-facing deployment.

## Run locally with persistent data

In the configured terminal run

```powershell
$env:PORT = '3000'
.\bin\api.exe
```

Open http://127.0.0.1:3000 and use the key saved earlier. Use Ctrl+C to stop. You can optionally set INGEST_DATABASE_URL before startup to enable the stream routes. Unlike the two standalone servers, this process serves enabled routes on the same port. Configure sources according to [production.md](production.md#api-and-event-sources).

## Deploy to Vercel

1. Push the project source to a Git repository, including vercel.json, go.mod, go.sum, cmd/api/web, internal and telemetry. Do not upload bin, .env files, dumps or local credentials. The Go build does not use Docker Compose.
2. In Vercel select **Add New → Project**, import the repository and set the root to the repository root. Use **Go** as the Framework Preset. Keep the defaults for output and install. The included vercel.json builds `go build -o server ./cmd/api`. Vercel supplies PORT. Keep the project region close to PostgreSQL.
3. Under **Environment Variables**, add the values below to Production as server-side variables. For sensitive values, copy them one at a time from the configured terminal with `Set-Clipboard -Value $env:DASHBOARD_USERS` and similarly for the other variables. Clear your clipboard after saving. Configure Preview separately with a nonproduction database and unique keys, or restrict previews. Do not give untrusted pull requests access to production credentials.
4. Deploy. Use the project URL for sign-in. Redeploy after changing environment variables. For CLI deployment use a current CLI from the repository root after setting up the project.

```powershell
npx vercel@latest login
npx vercel@latest link
npx vercel@latest deploy --prod
```

| Variable | Required value |
|---|---|
| DATABASE_URL | Read-only PostgreSQL connection with the grants above. Start with pool_max_conns=4 as a query parameter and budget across all instances. |
| SCHEMASYNC_TOKEN | Independent random gate and metrics secret, at least 32 characters |
| DASHBOARD_USERS | Compact JSON array generated above |
| MIN_QUIET_WINDOW | Optional, defaults to 336h |
| INGEST_DATABASE_URL | Optional, restricted login with EXECUTE on public.ss_record. Without it the combined server leaves the ingestion routes disabled. |

Do not configure a localhost database URL on Vercel. No admin migrations run on HTTP requests. For connectivity, allow the deployed environment to reach your hosted PostgreSQL server. A serverless process can restart at any time. Audit events and telemetry are persisted in PostgreSQL, while process counters in /metrics are per-instance.

### Verify the deployed project

```powershell
$env:SCHEMASYNC_URL = 'https://YOUR-PROJECT.vercel.app'
(Invoke-WebRequest "$env:SCHEMASYNC_URL/healthz").StatusCode
(Invoke-WebRequest "$env:SCHEMASYNC_URL/readyz").StatusCode
.\bin\ss.exe gate API-001
```

Health and readiness should return 204. Gate exit 1 is expected for a blocked change. Exit 2 means an error. For protected deployments, authenticate the calling client through Vercel's protection layer as well. These commands assume the CLI can reach the service.

The continuous sscollect polling loop, source instrumentation, monitoring stack and backup jobs remain separate. Run them on supervised infrastructure or package the collector as a [Vercel Daemon](https://vercel.com/docs/daemons). Keep source and backup credentials out of the web app. There is no polling process inside incoming web requests. For the platform entrypoint see [Vercel's Go runtime](https://vercel.com/docs/functions/runtimes/go).

## Reproduce the checks

The optional browser test uses an installed Chrome, Node.js and Playwright Core. The full monitoring test also needs Python 3 and the test binaries installed by monitor-tools.ps1. Use a current Go race-compatible C compiler or the Windows instructions in [the operations guide](README.md#windows-race-check).

```powershell
npm.cmd install --prefix bin/webtools --no-audit --no-fund --ignore-scripts playwright-core@1.56.1
.\scripts\monitor-tools.ps1
go vet ./...
go test -count=1 ./...
pwsh -NoProfile -File .\scripts\check.ps1 -WithAlerts -BrowserTest
pwsh -NoProfile -File .\scripts\race.ps1
```

For the browser test alone use both -Dashboard and -BrowserTest. Browser screenshots are written under bin. Always run check.ps1 directly without redirecting its entire output on Windows.
