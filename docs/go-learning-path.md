# Go Learning Path

The architecture is the excuse; this is the actual curriculum. Each concept is listed with the phase
that introduces it and the specific place in the build where it stops being theoretical.

Read the linked docs *when you hit the problem*, not before. Concepts learned in response to a real
bug stick; concepts read cold do not.

## Phase 0 — The language itself

The one exception to "learn it when it bites": the core language is learned up front, in small
programs, so Phase 1 isn't spent fighting syntax. Full plan: [phase-0-go-fundamentals.md](phase-0-go-fundamentals.md).

| Concept | Where it bites | Reference |
|---|---|---|
| Toolchain: `go mod`, `go test`, `go vet`, `gofmt` | Day 1 — every later phase assumes these are reflexes | [How to Write Go Code](https://go.dev/doc/code) |
| Slices, maps, strings & runes | `append` overwriting a "different" slice; `len` of a UTF-8 string | [Go Slices: usage and internals](https://go.dev/blog/slices-intro) |
| Structs, methods, embedding | Composition instead of inheritance | [A Tour of Go](https://go.dev/tour/) |
| Interfaces, nil-interface trap | `err != nil` true for a nil `*MyErr` | [Go FAQ: nil error](https://go.dev/doc/faq#nil_error) |
| Errors, `defer`, `panic`/`recover` | `(value, error)` everywhere; deferred cleanup | [Defer, Panic, and Recover](https://go.dev/blog/defer-panic-and-recover) |
| Goroutines, channels, `select`, `sync` | The concurrent fetcher and the leak exercise | [Concurrency is not parallelism](https://go.dev/blog/waza-talk) |
| Generics basics, `slices`/`maps` packages | Writing `Map`/`Filter` and finding the stdlib already has most of it | [Generics tutorial](https://go.dev/doc/tutorial/generics) |
| stdlib `net/http` + `httptest` | The `notesapi` milestone — a miniature Phase 1 service | [Writing Web Applications](https://go.dev/doc/articles/wiki/) |

## Phase 1 — Language and stdlib fundamentals

| Concept | Where it bites | Reference |
|---|---|---|
| Modules & workspaces | `go.work` + 6 modules; a missing `use` line breaks the build | [Workspaces tutorial](https://go.dev/doc/tutorial/workspaces) |
| Package layout & visibility | Deciding what goes in `internal/` vs `pkg/`; capitalisation as your only access modifier | [Organizing a Go module](https://go.dev/doc/modules/layout) |
| Structs, methods, pointer vs. value receivers | Domain entities; mutating a value receiver and watching the change vanish | [Effective Go: methods](https://go.dev/doc/effective_go#methods) |
| Interfaces & the consumer-defined interface | `service` depending on a `Repository` interface it declares itself, so you can fake it in tests | [Effective Go: interfaces](https://go.dev/doc/effective_go#interfaces) |
| Errors, wrapping, `errors.Is`/`As` | Translating `ErrProductNotFound` from repository → service → HTTP 404 without leaking layers | [Working with Errors](https://go.dev/blog/go1.13-errors) |
| `context.Context` | Cancelling a slow catalog query when the client disconnects | [Contexts](https://go.dev/blog/context) |
| `net/http` handlers & middleware | Writing auth middleware and realising it's just `func(http.Handler) http.Handler` | [net/http](https://pkg.go.dev/net/http) |
| JSON encode/decode & struct tags | Request DTOs; discovering why an unexported field silently doesn't marshal | [encoding/json](https://pkg.go.dev/encoding/json) |
| `log/slog` | Structured logs with a correlation ID across 6 services | [log/slog](https://pkg.go.dev/log/slog) |
| Graceful shutdown & signals | `signal.NotifyContext` + `srv.Shutdown`; killing a service mid-request | [http.Server.Shutdown](https://pkg.go.dev/net/http#Server.Shutdown) |
| Table-driven tests & subtests | Order state machine transitions — the ideal table test | [Table-driven tests](https://go.dev/wiki/TableDrivenTests) |
| Database transactions | GORM `db.Transaction`, and why order + line items must commit together | [GORM transactions](https://gorm.io/docs/transactions.html) |
| `time` handling | Storing UTC, JWT expiry, cart TTL; never `time.Now()` in a testable function | [time](https://pkg.go.dev/time) |

## Phase 2 — Concurrency and distributed correctness

| Concept | Where it bites | Reference |
|---|---|---|
| Goroutines & `select` | The outbox publisher loop: ticker vs. shutdown signal | [Concurrency](https://go.dev/tour/concurrency/1) |
| Channels & worker pools | Processing NATS messages concurrently with bounded parallelism | [Go Concurrency Patterns](https://go.dev/blog/pipelines) |
| `sync.Mutex`, `sync.WaitGroup`, `sync.Once` | Shared state in the saga orchestrator; one-time client init | [sync](https://pkg.go.dev/sync) |
| `golang.org/x/sync/errgroup` | Fan-out calls to Catalog + Inventory + Pricing, first error cancels the rest | [errgroup](https://pkg.go.dev/golang.org/x/sync/errgroup) |
| The race detector | Run `go test -race` on the reservation logic. It *will* find something | [Data Race Detector](https://go.dev/doc/articles/race_detector) |
| Row-level locking | `SELECT … FOR UPDATE` on stock; the lost-update bug that only appears under load | [GORM locking](https://gorm.io/docs/advanced_query.html#Locking) |
| Retries, backoff, jitter | Republishing outbox rows without hammering a struggling broker | — write it yourself; it's 30 lines |
| Idempotency | Same `order.placed` event delivered twice; one order, not two | — this is a design skill, not an API |
| protobuf & code generation | `buf generate` producing Go types from `.proto` contracts | [Protocol Buffers in Go](https://protobuf.dev/getting-started/gotutorial/) |
| gRPC: unary, errors, interceptors | Order → Inventory reservation call; mapping gRPC codes to domain errors | [gRPC Go basics](https://grpc.io/docs/languages/go/basics/) |
| OpenTelemetry instrumentation | One trace spanning gateway → order → inventory → payment | [OTel Go](https://opentelemetry.io/docs/languages/go/) |
| Integration testing with containers | Repository tests against real Postgres, real NATS | [testcontainers-go](https://golang.testcontainers.org/) |

## Phase 3 — Identity and security

| Concept | Where it bites | Reference |
|---|---|---|
| `crypto/ecdsa`, `crypto/rand`, `crypto/sha256` | Signing keys, unguessable codes and tokens, PKCE `S256` | [crypto](https://pkg.go.dev/crypto) |
| `crypto/subtle`, `crypto/hmac` | Constant-time secret comparison; no timing oracle on client secrets | [crypto/subtle](https://pkg.go.dev/crypto/subtle) |
| JWS/JWT libraries | Verifying with an `alg` allowlist; rejecting `none` and HS256 confusion | [go-jose](https://pkg.go.dev/github.com/go-jose/go-jose/v4) |
| `net/url` | Exact `redirect_uri` matching; building redirect URLs without injection | [net/url](https://pkg.go.dev/net/url) |
| Cookies & `html/template` | BFF session cookie flags; login/consent pages with CSRF tokens | [net/http Cookie](https://pkg.go.dev/net/http#Cookie) |
| `golang.org/x/oauth2` | Client side: social login, `clientcredentials`, cached `TokenSource` | [oauth2](https://pkg.go.dev/golang.org/x/oauth2) |
| gRPC per-RPC credentials & auth interceptors | Order → Payment carrying a scoped token | [grpc/credentials](https://pkg.go.dev/google.golang.org/grpc/credentials) |
| Concurrency-safe caches, `singleflight` | JWKS cache refresh on unknown `kid` without stampeding Auth | [singleflight](https://pkg.go.dev/golang.org/x/sync/singleflight) |
| Injectable clocks | Testing token expiry, code TTL, and leeway without `time.Sleep` | — design skill |

## Phase 4 — Performance and robustness

| Concept | Where it bites | Reference |
|---|---|---|
| Generics | A typed cache wrapper or `Result[T]` used across services | [Generics tutorial](https://go.dev/doc/tutorial/generics) |
| Benchmarks | `go test -bench` on the promotion rules engine before you "optimise" it | [testing](https://pkg.go.dev/testing#hdr-Benchmarks) |
| `pprof` — CPU, heap, goroutine | Finding the real bottleneck in cart pricing; finding a goroutine leak | [Profiling Go Programs](https://go.dev/blog/pprof) |
| Escape analysis & allocation | `go build -gcflags=-m`; why that innocent helper allocates per request | [Go memory model](https://go.dev/ref/mem) |
| `sync.Pool` & buffer reuse | Only after profiling proves it matters. Not before | [sync.Pool](https://pkg.go.dev/sync#Pool) |
| Circuit breakers & bulkheads | Shipping carrier API goes down; checkout must survive | [gobreaker](https://github.com/sony/gobreaker) |
| Rate limiting | Gateway-level token bucket per API key | [golang.org/x/time/rate](https://pkg.go.dev/golang.org/x/time/rate) |
| Cache invalidation | Product price changes; the cache still says the old one | — the hard part is your design, not the library |
| `httptest` & fake servers | Testing the shipping client without a live carrier | [net/http/httptest](https://pkg.go.dev/net/http/httptest) |

## Phase 5 — Scale, operations, data

| Concept | Where it bites | Reference |
|---|---|---|
| CQRS at scale | Analytics read model diverging from the source of truth | — architecture, not API |
| Change data capture | Debezium streaming Postgres WAL instead of app-level outbox | [Debezium](https://debezium.io/documentation/reference/stable/connectors/postgresql.html) |
| GC tuning & `GOMEMLIMIT` | A container OOM-killed under load | [A Guide to the Go GC](https://tip.golang.org/doc/gc-guide) |
| Load testing | k6 or vegeta against checkout; find the breaking point before it finds you | [k6](https://k6.io/docs/) |
| Graceful degradation under load | Shedding recommendation traffic to protect checkout | — design exercise |
| Kubernetes probes & lifecycle | Why `/readyz` failing during rollout is correct behaviour | [K8s probes](https://kubernetes.io/docs/tasks/configure-pod-container/configure-liveness-readiness-startup-probes/) |
| Failure injection | Kill Postgres mid-saga. Kill NATS. Explain what happened, then fix it | — the real exam |

## Reading, in priority order

1. [Effective Go](https://go.dev/doc/effective_go) — read it once now, again after Phase 1. It reads
   differently once you've written real Go.
2. [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments) — the shortest path to idiomatic
   code. Keep it open while you work.
3. [The Go Memory Model](https://go.dev/ref/mem) — before Phase 2's concurrency work.
4. [OAuth 2.0 Simplified](https://www.oauth.com/), Aaron Parecki — a readable companion before the
   Phase 3 RFCs.
5. *Designing Data-Intensive Applications*, Kleppmann — chapters 7–9 (transactions, distributed
   trouble, consistency) explain exactly why Phase 2's saga is shaped the way it is.
6. [Go Proverbs](https://go-proverbs.github.io/) — 20 minutes, and half of them will only make sense
   after you've been burned by the thing they warn about.

## How to know you actually understand it

Not "I built the service" — anyone can copy a shape. You understand a phase when you can answer its
questions without looking anything up:

- **Phase 0** — What is a slice header, and why can two slices overwrite each other? Why can a function
  returning a nil pointer as `error` make `err != nil` true? Who closes a channel?
- **Phase 1** — Why does `domain` import nothing? What breaks if the cart stores a product ID instead
  of a price snapshot? What does `srv.Shutdown` actually wait for?
- **Phase 2** — Why can't the broker give you exactly-once delivery? What happens if the service dies
  after payment capture but before the outbox row is published? Why must the reservation have a TTL?
- **Phase 3** — What exactly does PKCE protect against? Why must a resource server check `aud`, and
  what goes wrong if it trusts the token's `alg` header? Why doesn't the browser ever hold a token?
  How long can a disabled user keep calling your APIs, and why is that number a choice you made?
- **Phase 4** — Where did the request latency actually go, and how do you know rather than suspect?
  What does your circuit breaker do to in-flight requests when it opens?
- **Phase 5** — Which service fails first under load, and why that one? What data can you rebuild from
  events, and what is gone forever?
