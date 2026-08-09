# Go Learning Path

The architecture is the excuse; this is the actual curriculum. Each concept is listed with the phase
that introduces it and the specific place in the build where it stops being theoretical.

Read the linked docs *when you hit the problem*, not before. Concepts learned in response to a real
bug stick; concepts read cold do not.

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

## Phase 3 — Performance and robustness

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

## Phase 4 — Scale, operations, data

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
4. *Designing Data-Intensive Applications*, Kleppmann — chapters 7–9 (transactions, distributed
   trouble, consistency) explain exactly why Phase 2's saga is shaped the way it is.
5. [Go Proverbs](https://go-proverbs.github.io/) — 20 minutes, and half of them will only make sense
   after you've been burned by the thing they warn about.

## How to know you actually understand it

Not "I built the service" — anyone can copy a shape. You understand a phase when you can answer its
questions without looking anything up:

- **Phase 1** — Why does `domain` import nothing? What breaks if the cart stores a product ID instead
  of a price snapshot? What does `srv.Shutdown` actually wait for?
- **Phase 2** — Why can't the broker give you exactly-once delivery? What happens if the service dies
  after payment capture but before the outbox row is published? Why must the reservation have a TTL?
- **Phase 3** — Where did the request latency actually go, and how do you know rather than suspect?
  What does your circuit breaker do to in-flight requests when it opens?
- **Phase 4** — Which service fails first under load, and why that one? What data can you rebuild from
  events, and what is gone forever?
