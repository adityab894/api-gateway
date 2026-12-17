# SchemaSync agent rules

## What this project is
SchemaSync is an open-source (Apache-2.0) consumer registry and migration ledger.
It records who consumes a database column, API field or event field, tracks each consumer's migration status per planned change, and fails a pipeline step that would drop the old thing until every consumer has migrated. It does NOT run migrations, lint SQL, or replace schema registries.

## Stack
- Go 1.24+, standard library first. Add a dependency only with a one-line justification in the PR/walkthrough.
- Layout: cmd/ss (CLI), cmd/ssd (server), internal/{model,store,gate,manifest,ingest,notify,github,parse}.
- PostgreSQL for storage. SQL migrations are embedded and forward-only.
- net/http with Go 1.22+ pattern routing. No web framework.

## Non-negotiable behaviour (the gate)
- Gate passes only if: at least one consumer is registered; every consumer is migrated, or exempt/waived WITH a named approver; and the quiet window shows no references to the old asset from a migrated, unregistered or unattributed source.
- An empty registry never passes.
- The quiet window has a server-side minimum. Callers may lengthen it, never shorten it below the minimum.
- Exit codes: 0 pass, 1 gate failed, 2 error. Soft mode (--warn) always exits 0 but still prints failures.
- Never weaken a gate rule to make a test pass. If a rule seems wrong, stop and ask.

## Security and privacy
- Never commit secrets. Read credentials from environment variables.
- Database collectors use a read-only role. Never persist raw SQL text, bind values or row data. Persist only asset URN, consumer, source, timestamp, and query id.
- API tokens are stored hashed. Log no tokens.
- All SQL uses parameters. No string-built queries.

## Quality bar
- gofmt, go vet and go test ./... must pass before you report done.
- Table-driven tests for logic; integration tests behind the `integration` build tag.
- Every exported identifier has a doc comment. Errors are wrapped with context.
- Keep functions small. Prefer clear names over comments.

## Working agreement
- Produce an Implementation Plan before editing. Do not change files outside the milestone's scope.
- Finish with a Walkthrough listing: what changed, commands to verify, known gaps.
- If a requirement is ambiguous or a dependency cannot be fetched, stop and ask instead of guessing.
