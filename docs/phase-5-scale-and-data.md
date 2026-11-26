# Phase 5 — Scale, Operations, and Data

> **Goal:** finish the domain with Returns, build the data side (Analytics and Recommendations as
> read models fed by events), replace the polling outbox with change data capture, run everything on
> Kubernetes, and then **break it on purpose** with load and failure injection until you can predict
> how it fails.
>
> This is the capstone. The question stops being "does it work?" and becomes "how does it fail, how
> do I know, and how fast does it recover?"

## New Go concepts in this phase

`GOMEMLIMIT` and `GOGC` · the GC guide and reading `GODEBUG=gctrace=1` · container-aware
`GOMAXPROCS` · connection pool sizing (`SetMaxOpenConns`, `SetConnMaxLifetime`) under real load ·
batch processing with bounded worker pools and backpressure · large-scale event replay ·
`preStop` hooks and shutdown ordering on Kubernetes · building minimal container images
(multi-stage, `CGO_ENABLED=0`, distroless) · profile-guided optimisation (PGO) with `default.pgo`.

Details and links: [go-learning-path.md](go-learning-path.md#phase-5--scale-operations-data).

## Infrastructure added

| Component | Purpose |
|---|---|
| **kind** or **k3d** cluster | Kubernetes locally |
| **Debezium Server** with the NATS JetStream sink | CDC from Postgres WAL |
| **ClickHouse** (or Postgres with a star schema) | Analytics store |
| **k6** | Load testing |
| **Grafana Tempo / Loki** (optional) | Traces and logs in the same Grafana as metrics |

| Service | Port | Database |
|---|---|---|
| returns | 8093 | `returns_db` |
| analytics | 8094 | ClickHouse / `analytics_db` |
| recommendations | 8095 | `recs_db` + Redis |

---

## Service 14 — Returns

The second saga, and a harder one: it runs over days, involves a human, and reverses money.

### Responsibilities
- Return requests (RMA) for delivered orders inside a return window, per line item and quantity.
- Drive the return saga: request → approve/reject → label → received → inspect → refund → restock.
- Partial returns, partial refunds, and the coupon question (if a discount applied to the whole order,
  how much of it does a one-item return give back? Decide, document, test).

### Saga
```
1. Returns:   RMA requested (check window + eligibility from local read model)
2. Returns:   approved (auto for policy-eligible, manual otherwise)
3. Shipping:  return label created                        ── cancel label
4. Shipping:  shipment.return_received (event, days later)
5. Returns:   inspected → accepted / rejected
6. Payment:   Refund(amount for accepted lines)            ── manual queue (refunds can't be "undone")
7. Inventory: Adjust(+qty, reason=return)  [only if resellable]
8. Returns:   completed, outbox return.completed
```

**Long-running saga state** — this one may wait 30 days on step 4. Timers are persisted (a
`saga_timers` table, a sweeper), not `time.Sleep`. A deploy in the middle must not lose a single
return. This is where you seriously evaluate Temporal (see Phase 2 exercise 10).

### Acceptance criteria
- Return outside the window → rejected with a clear reason. Return quantity > purchased − already
  returned → **422**.
- Two concurrent return requests for the same line can't together exceed the purchased quantity.
- Restart every service while 20 returns are mid-saga at different steps: all complete correctly.
- Refund amount is computed from the **order's snapshot** (prices, discounts, tax) — never re-priced
  from current Pricing.
- Damaged item accepted for refund but not restocked; `stock_movements` reflects exactly what happened.
- Refund fails at the gateway three times → the return lands in the manual queue with an alert; it is
  not silently stuck.

---

## Service 15 — Analytics

A read model in the CQRS sense: disposable, rebuildable, eventually consistent.

### Responsibilities
- Consume **every** domain event into an analytics store.
- Serve dashboards: revenue by day/category, conversion funnel (cart → checkout → paid), top products,
  return rate by product, average saga duration, payment decline rate.
- Full rebuild by replaying event streams from the beginning.

### Rules
- Events can arrive **late and out of order**. Use `occurred_at` (event time), not arrival time, and
  decide how late is too late.
- Idempotent ingestion: `event_id` is the dedupe key (ClickHouse `ReplacingMergeTree`, or a unique
  constraint in Postgres).
- **Batch inserts.** One-row-per-event writes will not keep up. Buffer N events or T milliseconds,
  whichever first, then ack the batch — and think hard about what happens if you crash between insert
  and ack.

### Acceptance criteria
- Revenue in Analytics equals `SUM(total_cents)` of paid orders minus refunds in the source services,
  to the cent, after replay.
- Drop the analytics store and replay: identical dashboards. Record how long the replay takes for
  1 M events and what limited it (profile it).
- Analytics down for an hour → no effect on checkout; it catches up after.
- Ingestion sustains ≥ 5,000 events/s locally with bounded memory.

---

## Service 16 — Recommendations

### Responsibilities
- "Customers who bought X also bought Y" from order co-occurrence; "trending now" from recent views
  and purchases.
- A periodic batch job (worker pool, bounded memory) builds the model; results stored in Redis for
  fast reads.
- `GET /v1/recommendations/products/{id}` and `GET /v1/me/recommendations`.

### The important part — graceful degradation
Recommendations are **optional**. Under load or failure:
- Fallback to precomputed bestsellers, then to an empty list. Never an error on the product page.
- Strict timeout from the gateway/BFF (e.g. 150 ms). If it's late, the page renders without it.
- The first thing to be **shed** when the system is overloaded, so checkout keeps its capacity.

### Acceptance criteria
- Recommendations down → product pages and checkout unaffected; p99 product-page latency unchanged.
- Under a load test that saturates the cluster, recommendation requests are shed first and checkout
  success rate stays above your SLO.
- Rebuilding the model from replayed order events produces the same top-10 for a sample product.

---

## Foundation A — Change data capture instead of polling

Replace the polling outbox publisher in **one** service (Order) with Debezium reading the Postgres WAL
and publishing outbox rows to JetStream via the outbox event router.

- Keep the outbox table — CDC replaces the *publisher*, not the pattern.
- Compare: latency from commit to publish, load on Postgres, operational complexity, what happens on a
  Debezium restart (offsets), and what happens when the replication slot falls behind (WAL disk growth
  — find out on purpose, carefully).
- Decide whether to roll CDC out to the other services. Write the decision down with the numbers.

### Acceptance criteria
- Same Phase 2 outbox guarantees hold: rolled-back transactions publish nothing; a crash causes
  duplicates, never losses; consumers dedupe.
- Commit-to-publish latency measured for polling vs. CDC.

---

## Foundation B — Kubernetes

Run the whole system on a local cluster.

- Multi-stage Dockerfiles: `CGO_ENABLED=0`, `-trimpath`, distroless or scratch base, non-root user,
  < 30 MB images. Build info stamped via `-ldflags` and exposed on `/version`.
- Manifests with kustomize (or Helm): Deployments, Services, ConfigMaps, **Secrets** for DB URLs,
  client secrets, and signing keys.
- Probes: `startupProbe`, `livenessProbe` → `/healthz`, `readinessProbe` → `/readyz`. Understand why
  pointing liveness at `/readyz` causes cascading restarts when Postgres blips.
- Resources: requests and limits for CPU and memory. Set `GOMEMLIMIT` to ~90% of the memory limit.
  Confirm `GOMAXPROCS` respects the CPU limit (Go 1.25+ does this automatically — verify it in your
  version and in `/debug/pprof`).
- Graceful rollout: `preStop` sleep so endpoints are removed before shutdown, `terminationGracePeriod`
  > your `srv.Shutdown` timeout, `PodDisruptionBudget`s, rolling updates with `maxUnavailable: 0`.
- `HorizontalPodAutoscaler` on gateway and catalog.
- Postgres and NATS: run them in-cluster via operators or simple StatefulSets — and note that in
  production you'd likely use managed services.

### Acceptance criteria
- `kubectl rollout restart` of every Deployment while k6 runs checkout: **zero** failed requests.
- Kill a pod mid-saga: the saga completes on another replica (state was in Postgres).
- Two replicas of each outbox publisher / sweeper don't double-process — you've handled leader
  election or `SELECT … FOR UPDATE SKIP LOCKED`. Explain which and why.
- A pod exceeding its memory limit: observe `GOMEMLIMIT` making the GC work harder *before* the
  OOM-kill. Then remove it and watch the OOM-kill happen.

---

## Foundation C — Load testing and SLOs

- Define SLOs **before** testing, e.g.: checkout success ≥ 99.5%, checkout p95 < 800 ms, product page
  p95 < 200 ms.
- k6 scenarios: browse-heavy (90% reads), checkout spike (flash sale on one SKU with low stock), and
  a soak test (1 hour steady). Include OAuth: the BFF login flow and token refresh under load.
- Find the breaking point: increase load until an SLO breaks. Identify **which** resource saturated
  first (DB connections, CPU, a lock, a single NATS consumer) with metrics and profiles, not guesses.
- Fix the first bottleneck, re-run, find the next. Do at least three iterations and record each in
  `docs/decisions.md`.
- Try **PGO**: collect a CPU profile from production-like load, commit it as `default.pgo`, rebuild,
  and measure.

### Acceptance criteria
- Flash sale: 2,000 users, 100 units of stock → exactly 100 paid orders, 0 oversold, 0 dangling
  reservations, no 5xx — only clean "out of stock" responses.
- A written capacity statement: "this cluster handles N checkouts/s within SLO; the limit is X because
  Y".

---

## Foundation D — Failure injection

The real exam. For each scenario: **predict** the outcome in writing, run it, compare, fix.

| Scenario | Expected behaviour to aim for |
|---|---|
| Kill Postgres for `order_db` mid-saga for 60 s | Sagas pause and resume; no lost or duplicated money |
| Kill NATS for 5 min | Orders still placed; outboxes grow; full catch-up after |
| Network partition between Order and Inventory | Breaker opens, sagas compensate or wait — no oversell |
| Auth down for 10 min | Existing sessions keep working (JWKS cached); new logins fail gracefully |
| Clock skew of 3 min on one pod | Token validation leeway behaviour; reservation TTL behaviour |
| Slow disk / slow DB (add latency with `tc` or toxiproxy) | Timeouts fire, bulkheads hold, no pile-up |
| Poison message on a consumer | Lands in DLQ after `max_deliver`; other messages flow |
| Replication slot / outbox backlog of 1 M rows | Recovery time measured; alerting fired before customers noticed |

Use [Toxiproxy](https://github.com/Shopify/toxiproxy) for latency and partitions without touching code.

---

## Implementation order

1. Returns service and saga (domain first, while the system is still easy to run).
2. Analytics ingestion with batching; replay.
3. Recommendations with fallbacks.
4. Container images; get everything running on kind/k3d.
5. Probes, resources, `GOMEMLIMIT`, graceful rollout.
6. CDC for Order's outbox; compare.
7. SLOs, k6 scenarios, bottleneck iterations.
8. Failure-injection table, one row at a time.

## Traps this phase sets for you

1. **Liveness probe checking dependencies.** Postgres blips → every pod restarts → outage you caused.
2. **No `preStop` delay.** Pods get traffic after `Shutdown` starts — 502s on every deploy.
3. **Memory limit without `GOMEMLIMIT`.** The GC doesn't know about the container; OOM-kills under load.
4. **Two replicas of a singleton worker.** The sweeper or publisher runs twice and races itself.
5. **Analytics doing one insert per event.** Falls hours behind under modest load.
6. **Long-running saga using in-process timers.** A deploy during the 30-day return window loses it.
7. **Load testing without SLOs.** "It handled 300 rps" means nothing without "within what latency?".
8. **Optional features on the critical path.** Recommendations failing makes product pages fail.
9. **Replication slot left behind.** Debezium stopped, WAL grows until Postgres's disk fills.
10. **Connection pool math ignored.** 10 replicas × 50 connections = 500 > Postgres `max_connections`.

## Exercises

1. **Predict, then break.** For three failure-injection rows, write your prediction *before* running.
   Score yourself. The misses are the lessons.
2. **The pool equation.** Compute total DB connections across replicas, compare to `max_connections`,
   then scale the HPA until it breaks. Fix with per-pod pool sizing (or PgBouncer) and explain the
   trade-off.
3. **GC trace.** Run a service with `GODEBUG=gctrace=1` under load, with and without `GOMEMLIMIT`.
   Explain the difference in GC frequency.
4. **Shed load deliberately.** Implement priority-based shedding at the gateway (checkout > browse >
   recommendations). Show checkout SLO holding while recommendations are rejected.
5. **Rebuild the world.** Drop Search, Analytics, and Recommendations stores. Rebuild all three purely
   from JetStream replay. Time it. List what you *cannot* rebuild from events and why (it should be
   short — and it tells you which services are the sources of truth).
6. **Retro.** Read your `docs/decisions.md` from Phase 1. Which decisions held up, which didn't, and
   what would you do differently on day one? One page.

## Phase milestone — the capstone

On a local Kubernetes cluster:

- The end-to-end script (OAuth login → browse → cart → quote with coupon → checkout saga → shipping →
  delivery → review → return → refund) passes.
- A rolling restart of every service under load: zero failed checkouts.
- Flash sale: no oversell, clean rejections, SLOs met or a written explanation of which resource broke
  first.
- Every failure-injection row predicted, run, and documented.
- Search, Analytics, and Recommendations rebuilt from events alone.
- `go test -race ./...` green across every module.

And then: answer the "How to know you actually understand it" questions in
[go-learning-path.md](go-learning-path.md#how-to-know-you-actually-understand-it) from memory.
