# End-to-end tests

These tests build the real `cmd/server` binary and run it as a separate process. Each test gets its own server and a freshly migrated PostgreSQL. The tests talk to the server only over HTTP, the way the browser does.

```
make e2e
# or
go test -tags e2e -count=1 ./e2e/...
```

They sit behind the `e2e` build tag, so `make test` does not run them.

## What runs

| Part | In the tests |
| --- | --- |
| Server | The real binary, started with a minimal environment from a temporary directory. Your `.env` and real API keys are never read. |
| Database | `internal/testdb`: `TEST_DATABASE_URL` if set, otherwise an embedded PostgreSQL that is downloaded once. |
| Voice provider | `LIVE_PROVIDER=openai`, pointed at a local fake of the OpenAI Realtime `client_secrets` endpoint over TLS. It records the system prompt the server sends. |
| Summaries | No Gemini key is set, so every summary fails. The tests check that a failed summary is reported and can be retried. |

## Coverage

| File | Area |
| --- | --- |
| `server_test.go` | Health and readiness, JSON 404s for unknown API paths, security headers, `/features`, refusal to start with a bad config, and serving the frontend (skipped unless `frontend/out` is built). |
| `auth_test.go` | Sign-up validation, email normalisation, duplicate emails, identical errors for a wrong password and an unknown account, consent recorded once, password change and logout revoking old tokens, rate limiting of sign-in, malformed bodies. |
| `family_test.go` | Family member create, read, update and delete, field-level validation, the member limit, and isolation between parents. |
| `calls_test.go` | Calls blocked until the AI notice is accepted, ownership checks, ephemeral token minting, safety text (AI-not-therapist, crisis line) in the prompt, no API key or system prompt in browser responses, resume, transcript checks, finish, summary failure and retry, call list, cascading delete, provider outage. |
| `privacy_test.go` | No audio or binary columns in the schema, no password hash in user responses. |

## Not covered

- Gemini Live calls over `/ws/call`, and real summaries. Both need a Gemini key.
- Knowledge-graph memory and Insights (`KG_ENABLED=true`). These need PostgreSQL with pgvector and an embedding model.
- The browser UI. A Playwright suite would need Node and a browser on the test machine.

## Notes

- Expect one to two minutes for the first run, which compiles the server and downloads PostgreSQL. After that the suite takes about 10 seconds.
- On a machine with little memory, compiling `openai-go` can be killed by the OOM killer. Run `GOGC=50 go test -p 1 -tags e2e ./e2e/...` in that case.
- When a test fails, the log includes the server's output.
