// Package e2e holds end-to-end tests for Feelio.
//
// The tests build the real cmd/server binary, start it against a real PostgreSQL
// and a fake OpenAI Realtime provider, and drive it only over HTTP. They are
// behind the "e2e" build tag so `make test` stays fast. Run them with `make e2e`.
// See e2e/README.md.
package e2e
