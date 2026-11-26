# Roadmap — Go + Microservices E-Commerce, Phase by Phase

One page to orient yourself. Each phase has its own detailed spec (responsibilities, data model, API,
acceptance criteria, traps, exercises, milestone). Build in order; every phase ends with a working
system and a green `go test -race ./...`.

| # | Phase | You learn (Go) | You learn (distributed systems) | You build | Rough time* |
|---|---|---|---|---|---|
| 0 | [Go fundamentals](phase-0-go-fundamentals.md) | syntax, slices, interfaces, errors, goroutines, `net/http`, testing | — | `wordfreq` CLI, `notesapi` stdlib JSON API | 2–3 weeks |
| 1 | [Foundation](phase-1-foundation.md) | modules/workspaces, `context`, middleware, GORM transactions, slog, graceful shutdown | database per service, synchronous REST, idempotency keys | Auth (JWT), Catalog, Cart, Order, Payment, Gateway | 5–7 weeks |
| 2 | [Events & saga](phase-2-events-and-saga.md) | goroutines in anger, worker pools, `errgroup`, `-race`, gRPC, OpenTelemetry | **message queue (NATS JetStream)**, outbox, at-least-once + dedupe, saga + compensation, row locking | Inventory, Notification, Search; async checkout | 6–8 weeks |
| 3 | [Identity: OAuth 2.0 / OIDC](phase-3-identity-oauth.md) | `crypto/*`, JWKS caching, cookies, `html/template`, `x/oauth2`, gRPC credentials | **OAuth 2.0 authorization server**, PKCE, BFF, Client Credentials, scopes, key rotation, broker authz | Auth v2, `pkg/authn`, `shop-cli`, social login | 4–6 weeks |
| 4 | [Domain & resilience](phase-4-domain-expansion.md) | generics, benchmarks, pprof, escape analysis, `singleflight`, rate limiting | timeouts budgets, retries, circuit breakers, bulkheads, caching, metrics | Customer, Pricing/Promotions, Shipping, Reviews | 6–8 weeks |
| 5 | [Scale & data](phase-5-scale-and-data.md) | GC/`GOMEMLIMIT`, pool sizing, PGO, container builds | CQRS read models, CDC, Kubernetes, SLOs, load tests, failure injection | Returns, Analytics, Recommendations; k8s | 6–8 weeks |

\* At ~10–15 hours a week. These are guesses, not deadlines — CLAUDE.md says optimise for
understanding, and it means it.

## How the two big topics thread through the phases

**Asynchronous messaging (NATS JetStream)**
- Phase 1 — everything is synchronous on purpose, so you feel the coupling.
- Phase 2 — JetStream, event envelope, transactional outbox, idempotent consumers, DLQ, the checkout
  saga. *This is where async is introduced and made correct.*
- Phase 3 — the broker gets authorisation (per-service NATS users, subject permissions); Auth emits
  `user.*` events; you learn why tokens never go into events.
- Phase 4 — new consumers (Shipping, Reviews, Pricing read model); consumer lag as a metric.
- Phase 5 — CDC replaces the polling publisher; Analytics consumes everything; replay to rebuild.

**OAuth 2.0 / OpenID Connect**
- Phase 1 — a simple password → JWT endpoint. Deliberately naïve.
- Phase 2 — gRPC and NATS with *no* identity. Deliberately unsafe; you notice it.
- Phase 3 — Auth becomes an OAuth 2.0 + OIDC provider: Authorization Code + PKCE via a gateway BFF,
  a public CLI client, Client Credentials between services, JWKS + key rotation, social login as an
  OAuth client.
- Phase 4 — rate limiting by `client_id` / `sub`.
- Phase 5 — OAuth flows under load; Auth-down failure injection.

## Target architecture (end of Phase 5)

```mermaid
flowchart LR
    Browser -->|session cookie| GW[Gateway / BFF]
    CLI[shop-cli] -->|Bearer token| GW
    GW -->|Auth Code + PKCE| AUTH[Auth<br/>OAuth 2.0 / OIDC]
    AUTH -.->|social login| IDP[External IdP]
    GW -->|Bearer| CAT[Catalog] & CART[Cart] & ORD[Order] & CUST[Customer] & REV[Reviews] & SRCH[Search] & REC[Recommendations]
    ORD -->|gRPC + client credentials| INV[Inventory] & PAY[Payment] & PRC[Pricing]
    ORD & PAY & INV & CAT & AUTH & SHIP[Shipping] & RET[Returns] -->|outbox| NATS[(NATS JetStream)]
    NATS --> NOTIF[Notification] & SRCH & SHIP & REV & ANA[Analytics] & REC & PRC & RET
    SHIP <-->|breaker + webhooks| CARRIER[Fake carrier]
```

Every arrow into a service carries a token that the service validates itself. Every arrow into NATS
goes through a transactional outbox. Every arrow out of NATS lands on an idempotent consumer.

## Supporting docs

- [go-learning-path.md](go-learning-path.md) — concept → phase mapping and the self-check questions.
- `decisions.md` — you create this in Phase 1 and keep adding to it. Every exercise that says "write it
  down" goes here.
