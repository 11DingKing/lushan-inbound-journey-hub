# Lushan Inbound Journey Hub

Lushan Inbound Journey Hub is a Go backend for coordinating overseas travel leads through consented identity verification, itinerary confirmation, arrival handoff, visitor assistance, lost-contact escalation, departure, and follow-up. Organizations only see cases they own, originated, or can access through an active, purpose-specific consent grant.

## Architecture

The domain package owns state machines and invariants. Services coordinate authorization and cross-entity transactions through repository contracts. The SQLite adapter provides versioned migrations, conditional updates, persistent idempotency records, audit events, and leased worker jobs. HTTP handlers expose stable JSON error codes and redact passport fingerprints. The worker recovers expired leases after restart and applies bounded exponential backoff.

The initial migration creates organizations, users, sessions, traveler cases, consent grants, service points, itinerary segments, service requests, handoffs, worker jobs, audit events, idempotency keys, and migration history. Foreign keys, uniqueness constraints, partial indexes, time fields, and version columns enforce the main invariants.

## Run

Use Go 1.24 or newer. The default bootstrap password is intended only for local development and must be overridden in deployed environments.

```sh
cp .env.example .env
go run ./cmd/server
```

The API listens on `:8080` by default. `GET /healthz` checks process liveness and `GET /readyz` checks the database and applied migrations. Login is available at `POST /v1/login`; all other `/v1` routes require a Bearer session token. Mutating case creation also requires an `Idempotency-Key` header.

## Verification

```sh
go test ./... -count=1
go test -race ./... -count=1
go vet ./...
go build ./...
docker build --platform linux/amd64 -t lushan-journey:amd64 .
docker build --platform linux/arm64 -t lushan-journey:arm64 .
```

The Docker image starts `./cmd/server`'s compiled binary as a non-root user, persists SQLite under `/data`, and includes an image health check against the real HTTP liveness endpoint.
