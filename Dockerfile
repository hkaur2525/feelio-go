# syntax=docker/dockerfile:1

# ---- 1. Build the static Next.js export -------------------------------------
FROM node:26-alpine AS web
WORKDIR /app/frontend
COPY frontend/package.json frontend/package-lock.json frontend/.npmrc ./
RUN npm ci
COPY frontend/ ./
# Which Insights page to build in: classic or charts (empty keeps the code default).
ARG NEXT_PUBLIC_INSIGHTS_VIEW=
RUN npm run build

# ---- 2. Build the Go binary with the export embedded --------------------------
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# frontend/out is excluded by .dockerignore; take it from the web stage.
COPY --from=web /app/frontend/out ./frontend/out
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/feelio ./cmd/server

# ---- 3. Minimal runtime (includes CA certificates for Neon + Gemini TLS) ------
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/feelio /feelio
ENV APP_ENV=production
USER nonroot:nonroot
EXPOSE 8080
# Run migrations with the same image: `/feelio migrate up` (e.g. as a Cloud Run job).
ENTRYPOINT ["/feelio"]
