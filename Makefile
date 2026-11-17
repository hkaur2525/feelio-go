SHELL := /bin/bash
GO ?= go
# Skip Go files that npm packages ship inside frontend/node_modules.
PKGS = $(shell $(GO) list ./... | grep -v /node_modules/)

.PHONY: dev-db run build test e2e vet fmt migrate-up migrate-down migrate-version sqlc frontend-build frontend-dev docker

# Local PostgreSQL without Neon or Docker (prints a DATABASE_URL to export).
dev-db:
	$(GO) run ./cmd/devdb

run:
	$(GO) run ./cmd/server

build:
	$(GO) build -o bin/feelio ./cmd/server

test:
	$(GO) test -race $(PKGS)

# End-to-end tests: build the real server, run it against PostgreSQL and a fake voice provider.
e2e:
	$(GO) test -tags e2e -count=1 -timeout 15m ./e2e/...

vet:
	$(GO) vet $(PKGS)

fmt:
	gofmt -l -w .

# Migrations (use the direct, non-pooled Neon DSN via DATABASE_URL_DIRECT).
migrate-up:
	$(GO) run ./cmd/server migrate up

migrate-down:
	$(GO) run ./cmd/server migrate down 1

migrate-version:
	$(GO) run ./cmd/server migrate version

sqlc:
	$(GO) run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0 generate

# Which Insights page the build shows: classic or charts. Empty keeps the default in
# frontend/lib/insights-view.ts. Next.js inlines it at build time, so changing it needs a rebuild.
#   make frontend-build INSIGHTS_VIEW=charts
#   NEXT_PUBLIC_INSIGHTS_VIEW=charts make frontend-build
INSIGHTS_VIEW ?= $(NEXT_PUBLIC_INSIGHTS_VIEW)

frontend-build:
	cd frontend && npm ci && NEXT_PUBLIC_INSIGHTS_VIEW='$(INSIGHTS_VIEW)' npm run build

frontend-dev:
	cd frontend && npm run dev

docker:
	docker build --build-arg NEXT_PUBLIC_INSIGHTS_VIEW='$(INSIGHTS_VIEW)' -t feelio:local .
