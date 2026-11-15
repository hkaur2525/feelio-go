# Runbook

## Where to look

- **Logs:** Cloud Logging, service `feelio`. JSON with `severity`, `message`, and a `request_id` that
  matches the `X-Request-ID` response header. Call events carry `call_id`. Query strings (which hold
  call tickets) are never logged; transcripts are never logged.
- **Health:** `/healthz` (process up), `/readyz` (database reachable).
- **Capacity:** at `MAX_CONCURRENT_CALLS` an instance answers new calls with `503 at_capacity` and
  `Retry-After: 5`; the browser retries with backoff and Cloud Run adds instances.

## Common situations

**Users report "Feelio is busy".** Instances are at call capacity. Raise `maxScale`, or raise
`MAX_CONCURRENT_CALLS` and `containerConcurrency` together if CPU and memory allow (watch
instance CPU in Cloud Monitoring first).

**Calls drop every N minutes.** Expected at the request timeout (3600 s) or on deploys: the browser
reconnects and the call resumes. If it happens much more often, check `reconnecting` bursts in the logs
and whether instances are being recycled (OOM = raise memory).

**A call shows "Summary on its way…" or "Summary unavailable".** Summaries run in the background after a
call, using `SUMMARY_MODEL` (default `gemini-3.6-flash`), then each model in `SUMMARY_FALLBACK_MODELS`
(default `gemini-2.5-flash`), with a 20 s limit per model. If all fail the call becomes `failed` and the
parent can press **Try again** on the call page (`POST /api/v1/calls/{id}/summary`). A summary still
"pending" after 10 minutes (for example the instance restarted mid-summary) is marked failed by the
sweeper. Look for `summary model failed` / `summary used a fallback model` / `summary failed` in the logs.
Frequent fallback use means the primary model is unhealthy: change `SUMMARY_MODEL`. Newest models are
sometimes overloaded (503/504), which is why a stable model is the default. Transcripts are saved first,
so nothing is lost.

**Calls stuck "In progress".** The sweeper (runs every minute on every instance) finalises any
in-progress call with no checkpoint for 3 minutes. If one remains, check that at least one instance is
running and the logs for `stale call sweep failed`.

**Gemini key leaked/rotated.** Add a new secret version, then `gcloud run services update feelio --region R`
(a new revision picks up `latest`). Disable the old key in Google AI Studio / Cloud console.

**Sign everyone out (suspected token theft).** Rotate `feelio-jwt-secret` and redeploy; all tokens stop
validating. To sign out one user, they use Sign out (bumps `token_version`), or run
`UPDATE users SET token_version = token_version + 1 WHERE email = '…';`.

**Delete a family's data (request).** Delete the user: `DELETE FROM users WHERE email = '…';` cascades to
family members and calls. Deleting a family member removes their calls too.

## Migrations

```sh
# forward (also done by deploy/cloudbuild.yaml)
DATABASE_URL_DIRECT=… go run ./cmd/server migrate up
# roll back the last migration
DATABASE_URL_DIRECT=… go run ./cmd/server migrate down 1
# a failed migration leaves the version "dirty": fix the database by hand, then
DATABASE_URL_DIRECT=… go run ./cmd/server migrate force <last-good-version>
```

Always write the `.down.sql`; a test fails if one is missing and another applies up, down and up
again against a real PostgreSQL.

## Security reminders

- Access tokens last 7 days and live in the browser's `localStorage`. Any XSS can steal them; that is why
  scripts are restricted by CSP and the frontend never renders untrusted HTML. Do not add
  `dangerouslySetInnerHTML` or third-party scripts without review.
- Rate limits are per instance (in memory). They slow brute force; they are not a global quota.
- Review `internal/live/prompt.go` (safety rules and crisis lines), the summary risk logic in
  `internal/live/summary.go`, and `frontend/lib/profile-questions.json` with qualified people before launch.

## Load testing

```sh
FEELIO_LOAD_TEST=1 FEELIO_LOAD_CALLS=200 go test -race -run TestLoad -timeout 10m ./internal/live/
```

This uses a fake model and a real PostgreSQL: it validates our concurrency, cleanup and database load,
not Gemini's rate limits. Check your Gemini quota for concurrent Live sessions before raising capacity.
