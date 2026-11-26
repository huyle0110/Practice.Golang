# Distributed E-Commerce System (Go)

## Project purpose

A microservices e-commerce platform, built **by hand, service by service**, as a vehicle for learning
Go deeply and learning distributed systems the hard way — by hitting the real problems rather than
reading about them.

This is a learning project, not a product. Optimise for understanding, not for delivery speed. If a
choice is between "faster to finish" and "teaches me more", pick the second one.

## Learning goals

Concretely, by the end of Phase 5 you should be able to explain, from memory, without hand-waving:

- **Interfaces & composition** — why Go has no inheritance, when to accept an interface and return a
  struct, how to keep interfaces small and defined by the consumer.
- **`context.Context`** — how cancellation propagates across goroutines and HTTP/gRPC boundaries, why
  it's always the first parameter, and what a leaked context costs you.
- **Errors as values** — wrapping with `%w`, `errors.Is`/`errors.As`, sentinel vs. typed errors, and
  where an error should be handled vs. propagated.
- **Concurrency** — goroutines, channels, `select`, `sync.Mutex` vs. channels, `errgroup`, worker
  pools, and how to prove correctness with `-race`.
- **The `net/http` model** — what a `Handler` really is, why middleware is just function composition,
  connection lifecycle, timeouts, and graceful shutdown.
- **Testing discipline** — table-driven tests, interface seams for faking, integration tests against
  real Postgres, and benchmarks that mean something.
- **Distributed reality** — why exactly-once delivery doesn't exist, why every handler must be
  idempotent, what a saga compensates for, and why dual writes lose data.
- **Identity** — the four OAuth 2.0 roles, why Authorization Code needs PKCE, what an ID token is *not*
  for, how a resource server validates a JWT locally (and every check it must not skip), why services
  authenticate to each other, and how key rotation works without downtime.

See [Go learning path](docs/go-learning-path.md) for the concept-to-phase mapping.

## Prerequisites

> **Nothing is installed on this machine yet** — as of project start, only `git` (2.55.0) is present.
> Go, Docker, and the CLI tools below all need installing before Phase 1.

| Tool | Version | Install (PowerShell) | Verify |
|---|---|---|---|
| Go | 1.23+ | `winget install GoLang.Go` | `go version` |
| Docker Desktop | latest | `winget install Docker.DockerDesktop` | `docker --version` |
| golang-migrate | latest | `go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest` | `migrate -version` |
| buf (Phase 2+) | latest | `go install github.com/bufbuild/buf/cmd/buf@latest` | `buf --version` |

After installing Go, open a **new** terminal (PATH changes don't apply to existing sessions) and
confirm `go env GOPATH` — `%GOPATH%\bin` must be on PATH for `go install`-ed tools to be runnable.

## Repository layout

```
Practice.Golang/
├── go.work                     # Go workspace tying the service modules together
├── CLAUDE.md
├── docs/                       # phase specifications (this roadmap)
├── playground/                 # Phase 0 exercises — own module, NOT in go.work
├── pkg/                        # shared libraries — own module, imported by services
│   ├── httpx/                  # middleware, JSON helpers, error responses
│   ├── config/                 # env loading
│   ├── logging/                # slog setup
│   ├── events/                 # envelope, outbox, dedupe helpers (Phase 2)
│   ├── authn/                  # JWT/JWKS resource-server middleware + gRPC interceptor (Phase 3)
│   └── resilience/             # retry, breaker, bulkhead (Phase 4)
├── services/
│   ├── auth/                   # one Go module per service
│   │   ├── go.mod
│   │   ├── cmd/server/main.go
│   │   ├── internal/...
│   │   └── migrations/
│   ├── catalog/
│   └── ...
├── proto/                      # protobuf contracts (from Phase 2)
└── deploy/
    └── docker-compose.yml      # Postgres, NATS, Redis, and friends
```

**Why a workspace and not one module:** `go.work` lets each service have its own `go.mod` and
dependency set — real service independence — while still letting you edit `pkg/` and see the change
in every service immediately, with no `replace` directives or version publishing.

**Rule for `pkg/`:** shared *technical* code only (HTTP helpers, logging, config). Never shared
*domain* code. The moment two services import a shared `Order` struct, you have a distributed
monolith with extra network hops.

## Architecture principles

1. **Database per service.** Each service owns its schema and is the only thing that connects to its
   database. No cross-service joins, ever. If you need another service's data, call its API or consume
   its events.
2. **Sync for queries, async for facts.** Call synchronously when you need an answer *now* to continue
   (is this in stock? what's the price?). Emit an event when you're announcing something that already
   happened (order placed, payment captured). If a caller doesn't need the result, it shouldn't be
   waiting for it.
3. **Never dual-write.** Writing to your database and then publishing to a broker is two operations
   that can half-fail. Use the **transactional outbox**: write the event row in the *same database
   transaction* as the state change, and publish from the outbox table separately.
4. **Every handler is idempotent.** Retries and duplicate deliveries are guaranteed, not hypothetical.
   Every mutating endpoint takes an idempotency key; every event consumer tracks processed message
   IDs.
5. **Own your failure.** A service must degrade, not cascade. If Notification is down, orders still
   get placed. Timeouts on every outbound call — no exceptions.
6. **Read models are disposable.** Search and analytics data can always be rebuilt from events. Source
   of truth lives in exactly one service.
7. **The network is not a trust boundary** (from Phase 3). Every request carries a token — users via
   OAuth access tokens, services via Client Credentials — and every service validates it locally
   (signature, `iss`, `aud`, `exp`, scopes). No trusted headers. Events carry facts, never tokens.

## Tech stack

| Concern | Choice | Why |
|---|---|---|
| HTTP router | `net/http` + [chi](https://github.com/go-chi/chi) | Plain `http.Handler` — the whole stdlib middleware ecosystem works, nothing to unlearn |
| Internal transport | REST/JSON (Phase 1) → gRPC (Phase 2+) | Learn Go fundamentals first; add contracts-first codegen as a deliberate module |
| Database | PostgreSQL, one per service | Transactions, `FOR UPDATE`, `JSONB` — everything the outbox and reservations need |
| ORM | **GORM** | Chosen for velocity; see the transaction rules below, which are non-negotiable |
| Migrations | golang-migrate | Versioned, reviewable SQL. `AutoMigrate` is dev-only |
| Messaging | NATS JetStream (Phase 2+) | Go-native, persistent, far simpler to run than Kafka |
| Cache / cart store | Redis | Cart is hot and cheap to lose |
| Auth | JWT (Phase 1) → OAuth 2.0 + OpenID Connect authorization server (Phase 3) | Services validate locally via JWKS instead of calling Auth per request; Auth Code + PKCE for users, Client Credentials between services |
| Metrics | Prometheus + Grafana (Phase 4+) | You can't tune a breaker or a cache you can't see |
| Logging | `log/slog` | Stdlib structured logging, no dependency |
| Tracing | OpenTelemetry (Phase 2+) | A saga is undebuggable without distributed traces |
| Config | env vars | 12-factor; no config files to get out of sync |

### GORM rules (read this twice)

GORM's convenience hides the transaction boundaries this architecture depends on. These are hard
requirements, not style preferences:

- **State change + outbox write must share one transaction.** Use
  `db.Transaction(func(tx *gorm.DB) error { ... })` and pass `tx` all the way down. Two separate
  auto-committed calls is the dual-write bug this whole design exists to avoid.
- **Reservation and stock reads must lock.** Use
  `db.Clauses(clause.Locking{Strength: "UPDATE"})` — i.e. `SELECT … FOR UPDATE`. Read-modify-write
  without a lock is a lost update under concurrency, and it will not show up in single-user testing.
- **`AutoMigrate` is local-development only.** Every schema change also gets a numbered
  golang-migrate pair. Committing to `AutoMigrate` means you can never review or roll back a schema
  change.
- **Keep the SQL visible.** Run with GORM's logger at info level while developing, and read the
  queries it emits. Every phase has an exercise on this. An ORM you can't see through will eventually
  surprise you in production.

## Per-service conventions

Each service follows the same internal layout:

```
services/<name>/
├── cmd/server/main.go          # wiring only: config, db, router, shutdown
├── internal/
│   ├── domain/                 # entities + business rules, zero framework imports
│   ├── repository/             # GORM persistence, one interface per aggregate
│   ├── service/                # use cases; orchestrates domain + repository
│   └── handler/                # HTTP: decode, call service, encode. No business logic
├── migrations/
└── go.mod
```

Dependencies point inward: `handler → service → repository → domain`. `domain` imports nothing from
the layers above it. If `domain` needs to import GORM, the model is wrong.

**Non-negotiables in every service:**

- `context.Context` is the first parameter of every function that does I/O, and it is actually
  respected — passed to every query and outbound call.
- Errors are wrapped with context at each layer boundary: `fmt.Errorf("reserve stock: %w", err)`.
  Handlers translate domain errors to HTTP status codes; nothing below the handler knows about HTTP.
- Structured logging with `log/slog`, always including the correlation ID from the request context.
  No `fmt.Println`.
- `GET /healthz` (process alive) and `GET /readyz` (dependencies reachable) — these are different
  questions and must not share an implementation.
- Graceful shutdown: `signal.NotifyContext`, then `srv.Shutdown(ctx)` with a timeout. In-flight
  requests finish; new ones are refused.
- Config from env, parsed and validated **once** at startup. Fail fast and loudly on a missing
  required var — never default a database URL.
- Table-driven tests for domain logic; integration tests against real Postgres in Docker for
  repositories. Run `go test -race ./...` before considering anything done.

## Phases

Build them in order. Each ends in a working system, not a half-migration. Overview and rough timeline:
[roadmap.md](docs/roadmap.md).

| Phase | Focus | Doc |
|---|---|---|
| 0 | Go language, toolchain, stdlib `net/http`, concurrency basics — no services yet | [phase-0-go-fundamentals.md](docs/phase-0-go-fundamentals.md) |
| 1 | Auth, Catalog, Cart, Order, Payment, Gateway — a working store over REST | [phase-1-foundation.md](docs/phase-1-foundation.md) |
| 2 | Inventory, Notification, Search + NATS JetStream, outbox, checkout saga, gRPC, tracing | [phase-2-events-and-saga.md](docs/phase-2-events-and-saga.md) |
| 3 | OAuth 2.0 / OIDC authorization server, PKCE, BFF, Client Credentials, JWKS, social login | [phase-3-identity-oauth.md](docs/phase-3-identity-oauth.md) |
| 4 | Customer, Pricing/Promotions, Shipping, Reviews + resilience, caching, metrics, profiling | [phase-4-domain-expansion.md](docs/phase-4-domain-expansion.md) |
| 5 | Returns, Analytics, Recommendations + CDC, Kubernetes, load testing, failure injection | [phase-5-scale-and-data.md](docs/phase-5-scale-and-data.md) |

---

## How to help me (instructions for Claude)

I am building this **myself**, to learn. Writing the code for me destroys the point of the project.

**Do:**
- Explain concepts, trade-offs, and the *why* behind a pattern.
- Review code I've written — bugs, idiomatic style, missed edge cases, race conditions. Be direct.
- Answer "which stdlib package handles this?" and point me at official docs.
- When I'm stuck, give me **the next hint**, not the solution. Ask me a question that unblocks my own
  thinking.
- Tell me when my design is wrong, and why, before I build on top of it.
- Help with genuinely peripheral things freely: docker-compose files, Makefiles, SQL migrations, CI
  config. The learning is in the Go and the architecture.

**Don't:**
- Write handler/service/repository implementations unless I explicitly ask ("write this for me",
  "show me the code"). Default to explaining instead.
- Fill in a function body because I pasted a signature. Assume I want a review or a hint.
- Scaffold whole services. I write `main.go` for every one of them.
- Hand me the answer to a documented exercise or trap in the phase files — those are deliberate.

**When reviewing my code, weight these heavily:** missing `context` propagation, unwrapped errors,
missing transaction boundaries around outbox writes, unlocked read-modify-write, non-idempotent
handlers, goroutine leaks, and missing timeouts on outbound calls. Those are the mistakes this
architecture punishes.
