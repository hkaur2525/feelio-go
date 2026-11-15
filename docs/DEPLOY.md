# Deploying to Google Cloud Run

> These steps have **not** been run end to end yet (no Docker or GCP access during development).
> The config follows Google's guidance for WebSocket services; treat the first deploy as a test.

## What the deployment looks like

One container (`Dockerfile`) contains the Go server and the exported frontend. Cloud Run terminates
HTTPS (required for the microphone), the browser connects to the same host for the site, the API and
the call WebSocket. PostgreSQL is Neon, reached over the public internet with TLS.

## Why the deploy flags in `deploy/cloudbuild.yaml` (`deploy` step) are what they are

| Setting | Value | Reason |
| --- | --- | --- |
| `timeoutSeconds` | 3600 | A WebSocket is a long HTTP request limited by the request timeout. 3600 s is the maximum. The browser reconnects and the call resumes when it fires, and calls are capped at `MAX_CALL_MINUTES` (30) anyway. |
| `containerConcurrency` | 60 | One call = one concurrent request. `MAX_CONCURRENT_CALLS` is 50, leaving headroom for normal API requests. The server returns `503 Retry-After` beyond 50. Tune after a load test. |
| `minScale` | 1 | No cold start for the first caller. |
| `cpu-throttling` | `false` | CPU stays allocated, so checkpoints and background summaries are never starved after a request ends. Required: summaries run after the call's WebSocket has closed. |
| `sessionAffinity` | `true` | Best effort to return a reconnecting browser to the same instance. **Nothing depends on it**: calls are resumable from PostgreSQL on any instance. |
| port | unnamed 8080 | Do not use end-to-end HTTP/2 (`h2c`); it breaks WebSockets on Cloud Run. |
| SIGTERM | handled | On deploy/scale-in the server checkpoints active calls and closes sockets with code 1012; browsers reconnect to another instance within seconds. Cloud Run allows about 10 s. |

## One-time setup

```sh
PROJECT=my-project; REGION=us-central1
gcloud config set project $PROJECT
gcloud services enable run.googleapis.com cloudbuild.googleapis.com artifactregistry.googleapis.com secretmanager.googleapis.com

gcloud artifacts repositories create feelio --repository-format=docker --location=$REGION

# Runtime identity (only needs to read its secrets)
gcloud iam service-accounts create feelio-run

# Secrets (never put these in the repo or in env var files)
printf '%s' 'postgres://…pooled…?sslmode=require'  | gcloud secrets create feelio-database-url --data-file=-
printf '%s' 'postgres://…direct…?sslmode=require'  | gcloud secrets create feelio-database-url-direct --data-file=-
printf '%s' "$GEMINI_API_KEY"                      | gcloud secrets create feelio-gemini-api-key --data-file=-
openssl rand -base64 48 | tr -d '\n'               | gcloud secrets create feelio-jwt-secret --data-file=-

for s in feelio-database-url feelio-database-url-direct feelio-gemini-api-key feelio-jwt-secret; do
  gcloud secrets add-iam-policy-binding $s \
    --member=serviceAccount:feelio-run@$PROJECT.iam.gserviceaccount.com --role=roles/secretmanager.secretAccessor
done
```

Cloud Build's service account needs to deploy services and jobs and act as `feelio-run`
(`roles/run.admin`, `roles/iam.serviceAccountUser`, `roles/artifactregistry.writer`).

Neon notes:

- `feelio-database-url` is the **pooled** string (host contains `-pooler`); the service sets
  `DATABASE_SIMPLE_PROTOCOL=true` for it.
- `feelio-database-url-direct` is the **non-pooled** string, used only by the migration job.
- Pick the Neon region closest to `$REGION`. Neon auto-suspends idle compute; the server retries the first
  connection for up to 30 s so a cold database doesn't fail startup.

## Deploy

```sh
gcloud builds submit --config deploy/cloudbuild.yaml --substitutions _REGION=$REGION
```

This builds the image, runs migrations as a Cloud Run job (`feelio-migrate`, `migrate up`), then
deploys the service. Migrations run **before** the new revision serves traffic, so make them
backwards compatible with the previous revision (add columns before using them; drop later).

Open the service URL, sign up, add a family member, and try a call on a phone.

## Checking it

```sh
URL=$(gcloud run services describe feelio --region $REGION --format='value(status.url)')
curl -s $URL/healthz      # {"status":"ok"}
curl -s $URL/readyz       # {"status":"ready"} once the database answers
curl -sI $URL/ | grep -i -E 'content-security|strict-transport|x-frame'
```

## Content-Security-Policy

In production the page CSP is **enforced** (`CSP_MODE=enforce`), with inline scripts allowed only by
hash. It was designed without access to a real browser. After the first deploy, open the site in
Chrome with DevTools and walk through a call: if the console shows CSP violations (the avatar or
audio failing to load), set `CSP_MODE=report-only` on the service while you fix
`buildCSP` in `internal/web/security.go`.

## Custom domain

Map a domain to the service (Cloud Run domain mappings or a load balancer). If you serve the app from a
different origin than the API, add that origin to `ALLOWED_ORIGINS`. For the default same-origin setup
nothing is needed.
