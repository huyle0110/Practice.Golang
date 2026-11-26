# Phase 2 — Events, Inventory, and the Saga

> **Goal:** replace Phase 1's synchronous checkout with an event-driven system that survives partial
> failure. Introduce NATS JetStream, the transactional outbox, a real checkout saga with compensating
> actions, gRPC for internal calls, and distributed tracing.
>
> This is the phase where the project stops being "several web apps" and becomes a distributed system.
> It is also the phase where things will break in ways your Phase 1 instincts don't cover. That's the
> curriculum.

## New Go concepts in this phase

Goroutines and `select` · channels and bounded worker pools · `sync.Mutex`/`WaitGroup`/`Once` ·
`errgroup` for fan-out · the race detector · `SELECT … FOR UPDATE` via GORM locking clauses · retries
with exponential backoff and jitter · idempotency as a design discipline · protobuf and `buf` codegen ·
gRPC unary calls, status codes, interceptors · OpenTelemetry instrumentation · integration tests with
testcontainers.

Details and links: [go-learning-path.md](go-learning-path.md#phase-2--concurrency-and-distributed-correctness).

## Infrastructure added

`deploy/docker-compose.yml` gains: **NATS with JetStream enabled**, **OpenSearch** (or Typesense) for
Search, **Jaeger** (or Grafana Tempo) for traces, plus `inventory_db`, `notification_db`, and
`search_db` in Postgres.

New ports: inventory `8086`, notification `8087`, search `8088`.

---

## Foundation A — Event conventions

Get these right before writing a single consumer; changing them later means rewriting every service.

**Envelope** — every event, no exceptions:
```
{
  event_id:        uuid,        // unique per event; consumers dedupe on this
  event_type:      string,      // "order.placed"
  event_version:   int,         // 1 — you will need this
  aggregate_id:    string,      // the order/product/payment ID
  correlation_id:  string,      // flows from the original HTTP request
  causation_id:    string,      // the event_id that caused this one
  occurred_at:     timestamptz, // UTC, when the fact happened, not when published
  payload:         object
}
```

`correlation_id` + `causation_id` let you reconstruct a causal chain across services. Without them,
debugging a saga means guessing.

**Naming:** `<aggregate>.<past-tense-verb>` — `order.placed`, `payment.captured`,
`inventory.reservation_expired`. Past tense matters: an event is a fact that already happened, not a
request. If you name one `order.create`, you've built a queued RPC, not an event.

**Subjects:** `ecom.<aggregate>.<event>`, one JetStream stream per aggregate with subject wildcards.
Durable consumers, explicit ack, `max_deliver` set, and a dead-letter subject for messages that
exhaust it.

**Payloads carry facts, not references.** `order.placed` includes the line items and totals. If a
consumer has to call back to Order to do its job, you've built a distributed `SELECT` with worse
failure modes.

## Foundation B — The transactional outbox

Every service that emits events gets this. It is the single most important pattern in the phase.

`outbox` table, identical in every service:
| Column | Type | Notes |
|---|---|---|
| `id` | uuid PK | becomes the `event_id` |
| `aggregate_type`, `aggregate_id` | text | |
| `event_type` | text | |
| `payload` | jsonb | the full envelope |
| `created_at` | timestamptz | |
| `published_at` | timestamptz null | null = not yet published |
| `attempts` | int default 0 | |
| `last_error` | text null | |

**The rule:** the outbox insert happens inside the same `db.Transaction` as the state change. A
separate goroutine polls for `published_at IS NULL`, publishes to NATS, and marks it published.

Why: if you write to Postgres and then publish to NATS as two operations, a crash between them means
an order exists that nothing downstream ever hears about — or an event fires for an order that rolled
back. There is no ordering of those two writes that is safe. The outbox turns two systems into one
transaction plus a retry.

**The publisher must be at-least-once, never exactly-once** — it can crash after publishing but before
marking `published_at`, and will republish. That's fine and expected. It's why consumers dedupe.

### Acceptance criteria
- `SELECT count(*) FROM outbox WHERE published_at IS NULL` drops to 0 within your poll interval.
- Kill the service between the publish and the mark (add a `panic()` there temporarily): on restart the
  event is republished, and the consumer processes it **once** thanks to dedupe.
- Roll back a transaction after the outbox insert: no row in `outbox`, no event on NATS.
- Stop NATS for 60 seconds while placing orders. Orders still succeed; `attempts` climbs; when NATS
  returns, every pending event publishes. Nothing is lost.
- Consumers track processed `event_id`s in a `processed_events` table with a unique constraint —
  delivering the same event 5 times has the same effect as once.

---

## Service 7 — Inventory

Extracted from Catalog. The hardest correctness problem in the system lives here.

### Responsibilities
- Own stock levels per SKU per warehouse.
- Reservations with a **TTL**: `Reserve` → `Commit` or `Release`, and expire on their own if neither
  arrives.
- Emit low-stock and out-of-stock events.

### Not responsible for
- Product metadata (Catalog). Inventory knows SKUs, not names or prices.
- Deciding whether to sell an out-of-stock item — that's a business policy Order applies.

### Data model — `inventory_db`

`stock_items`: `id` uuid PK, `sku` text, `warehouse_id` uuid, `quantity_on_hand` int,
`quantity_reserved` int, `reorder_level` int, `version` int, `updated_at`.
**Unique index on `(sku, warehouse_id)`.**

Available = `quantity_on_hand - quantity_reserved`. Never store it; always derive it. A stored
denormalised total will drift, and you won't notice until you oversell.

`reservations`: `id` uuid PK, `order_id` uuid indexed, `idempotency_key` text unique,
`status` text (`held`|`committed`|`released`|`expired`), `expires_at` timestamptz indexed,
`created_at`, `updated_at`.

`reservation_items`: `id`, `reservation_id` FK, `sku`, `warehouse_id`, `quantity`.

`stock_movements`: append-only ledger — `id`, `sku`, `warehouse_id`, `delta` int, `reason` text,
`reference_id`, `created_at`. Every change to stock writes a row here. When your numbers eventually
disagree with reality, this ledger is the only thing that tells you why.

### API contract (gRPC — this is the service that justifies it)

| RPC | Request → Response | Notes |
|---|---|---|
| `CheckAvailability` | `[]{sku, qty}` → per-SKU available | read-only, no lock |
| `Reserve` | `{order_id, items, ttl_seconds, idempotency_key}` → `{reservation_id, expires_at}` | **must lock rows**; partial reservation is not allowed — all items or none |
| `Commit` | `{reservation_id}` → ok | decrements `on_hand`, clears `reserved` |
| `Release` | `{reservation_id}` → ok | idempotent; releasing twice is fine |
| `Adjust` | `{sku, warehouse_id, delta, reason}` → ok | admin restock/shrinkage |

**Locking is mandatory.** Read stock with `db.Clauses(clause.Locking{Strength: "UPDATE"})` inside the
transaction that writes the reservation. Read-modify-write without the lock is a lost update: two
concurrent orders both read "5 available", both reserve 5, and you've sold 10 units of 5.

**The expiry sweeper** is a background goroutine: find `status='held' AND expires_at < now()`, release
them, emit `inventory.reservation_expired`. Without it, an abandoned checkout locks stock forever.
Reserve rows must be lockable by the sweeper too — think about the sweeper racing a `Commit`.

### Events
Emits: `inventory.reserved`, `inventory.committed`, `inventory.released`,
`inventory.reservation_expired`, `inventory.low_stock`, `inventory.out_of_stock`.
Consumes: `product.created` (create a zero-stock row), `order.cancelled` (release).

### Acceptance criteria
- Stock 5. Two concurrent `Reserve` calls for 5 units each: exactly **one** succeeds, the other is
  rejected with a clear out-of-stock error. Run it 50 times in a loop — it must be one, every time.
- Stock 5. Reserve 3, then `CheckAvailability` reports **2**, while `quantity_on_hand` is still 5.
- Reserve with a 5-second TTL, wait 10 seconds without committing: reservation is `expired`, stock is
  available again, and `inventory.reservation_expired` was published.
- `Commit` after expiry returns an error and does **not** decrement stock. (Decide and document the
  Order-side consequence — this is a real production scenario.)
- `Release` called twice returns success both times, and stock is only restored once.
- Reserving 10 of a 2-item SKU alongside 1 of a plentiful SKU reserves **neither** — all-or-nothing.
- Sum of `stock_movements.delta` for a SKU equals its current `quantity_on_hand`. Assert this in a
  test; it's your integrity invariant.
- `go test -race` on concurrent reserve/commit/release is clean.

---

## Service 8 — Notification

### Responsibilities
- Pure event consumer. Render templates, send email/SMS/push, log every delivery.
- Respect user channel preferences and honour unsubscribes.
- Its own retry and dead-letter handling.

### Not responsible for
- Being called synchronously by anyone. **No service ever waits on Notification.** If it has an inbound
  API beyond admin/debug endpoints, the design is wrong.
- Deciding business meaning. It reacts to events; it doesn't interpret them.

### Data model — `notification_db`

`templates`: `id`, `key` (e.g. `order.confirmed.email`), `channel`, `locale`, `subject`, `body`,
`version`. Unique on `(key, channel, locale, version)`.

`notifications`: `id`, `user_id`, `channel`, `template_key`, `event_id` **unique** (this is your
dedupe — one event, one notification), `status` (`pending`|`sent`|`failed`|`suppressed`),
`attempts`, `last_error`, `sent_at`, `created_at`.

`preferences`: `user_id`, `channel`, `category`, `enabled`.

Use `html/template` — not `text/template` — for email bodies. Understand why before you choose:
one escapes for HTML context, the other doesn't, and user-supplied product names go into these emails.

Ship a **fake sender** that writes to a directory or logs. You don't need real SMTP to learn this, and
you definitely don't want to accidentally send 500 test emails.

### Events
Consumes: `order.placed`, `order.confirmed`, `order.cancelled`, `payment.failed`,
`shipment.dispatched`, `inventory.out_of_stock` (admin alert). Emits nothing that others depend on.

### Acceptance criteria
- Publish `order.confirmed` manually via the NATS CLI: an email file appears with the order number
  rendered.
- Publish the **same event twice**: exactly one notification row, one email. The unique `event_id`
  constraint carries this.
- With the sender configured to fail: `attempts` increments with backoff, and after `max_deliver` the
  message lands on the dead-letter subject — it does not spin forever.
- Stop Notification entirely and place 5 orders. All 5 succeed normally. Start Notification: all 5
  emails arrive (JetStream retained them). **This is the payoff for async — confirm you can articulate
  it.**
- A user with `preferences.enabled = false` for marketing email gets order emails but not marketing
  ones, and the skipped one is recorded as `suppressed`, not silently dropped.
- A product named `<script>alert(1)</script>` renders escaped in the email body.

---

## Service 9 — Search

### Responsibilities
- A **read model**. Owns no source-of-truth data. Built entirely by consuming events.
- Full-text search, faceted filtering (category, price range, attributes), autocomplete, sorting.
- Full rebuild from scratch on demand.

### Not responsible for
- Accepting writes from clients. The only way data enters is via events.
- Being consistent immediately. It's eventually consistent by design — decide your acceptable lag and
  measure it.

### Data model
An OpenSearch index `products_v1`, denormalised into one document per product:
```
{ product_id, name, description, slug, category_path[], brand,
  variants: [{sku, attributes, price_cents}], min_price_cents, max_price_cents,
  in_stock: bool, rating_avg, updated_at, indexed_at }
```

`search_db` keeps only operational state: `indexing_state` (`last_event_id`, `last_indexed_at`) and a
`reindex_jobs` table.

**Alias-based reindexing:** index into `products_v2`, then atomically swap the `products` alias. Never
delete and rebuild in place — search would be down or wrong for the duration.

### Events
Consumes: `product.created`, `product.updated`, `product.price_changed`, `product.delisted`,
`inventory.out_of_stock`, `inventory.restocked`, and later `review.published` for ratings.
Emits nothing.

### API contract

| Method | Path | Notes |
|---|---|---|
| GET | `/v1/search?q=&category=&min_price=&max_price=&attrs=&sort=&page=` | returns items + facet counts |
| GET | `/v1/search/suggest?q=` | autocomplete, prefix-matched |
| POST | `/v1/admin/search/reindex` | full rebuild via alias swap |
| GET | `/v1/admin/search/lag` | seconds behind the event stream |

### Acceptance criteria
- Create a product in Catalog; within 5 seconds it is searchable by name.
- Change its price; the search result reflects the new price, and `min_price_cents` recomputes.
- Delist it; it disappears from search results but the document still exists (soft-excluded by filter).
- `GET /v1/search?q=` with a typo still finds the product (fuzziness configured).
- Facet counts match reality: filtering by the facet returns exactly the count the facet claimed.
- **Delete the entire index**, then `POST /v1/admin/search/reindex`: search fully recovers with no help
  from Catalog's database — only from replayed events. If you can't do this, your events aren't
  carrying enough information.
- During a reindex, `GET /v1/search` keeps serving results from the old index the whole time.
- Stop Search for 10 minutes while making catalog changes. On restart it catches up, and `/lag`
  returns to near zero.

---

## Foundation C — The checkout saga

Now rewrite Order's checkout. This is the centrepiece of the phase.

```
                      ┌─────────────── compensations (reverse order) ───────────────┐
                      ▼                                                             │
1. Order:     create order PENDING                          ── cancel order ────────┤
2. Pricing:   calculate total (Phase 4; static for now)     ── (nothing to undo)    │
3. Inventory: Reserve(items, ttl=15m)                       ── Release(reservation) ─┤
4. Payment:   Authorize + Capture                           ── Refund / Void ───────┤
5. Inventory: Commit(reservation)                           ── Adjust(+qty) ────────┘
6. Order:     status CONFIRMED, outbox order.confirmed
7. Shipping/Notification consume the event (no waiting)
```

**Requirements:**
- Persist saga state. A `saga_instances` table (`id`, `order_id`, `current_step`, `status`,
  `state` jsonb, `attempts`, `created_at`, `updated_at`) plus `saga_step_log` append-only. A saga that
  only exists in memory dies with the process, mid-flight, holding a reservation and a charge.
- Every step is idempotent and retried with backoff before compensating.
- Compensations run in **reverse order** and are themselves retried. A failed compensation is not a
  crash — it goes to a manual-intervention queue with an alert. Refunds sometimes need a human.
- Distinguish **retryable** (timeout, 503) from **terminal** (card declined, out of stock) failures.
  Retrying a declined card forever is a bug; not retrying a timeout is lost revenue.
- Recovery on startup: find `status='in_progress'` sagas and resume or compensate them.

**Write it by hand first.** Then read [Temporal's Go SDK](https://docs.temporal.io/develop/go) and
write up what it would have given you for free. Do not adopt Temporal before you've felt the problem —
you won't understand what it solves.

### Acceptance criteria
- Happy path: order `confirmed`, stock decremented once, payment captured once, exactly one
  `order.confirmed` event.
- **Payment declined** → reservation released, order `cancelled`, stock back to its original value,
  cart intact.
- **Inventory out of stock** → order `cancelled`, no payment attempted at all.
- **Kill the Order service between step 4 and step 5** (`panic()` after capture, before commit). On
  restart: the saga resumes, commits the reservation, and the order reaches `confirmed`. Money was
  taken; the order must not be lost. This is the single most important test in the phase.
- **Kill Order between step 3 and 4** → on restart, either it retries payment or it releases the
  reservation; either is defensible, but no reservation is left dangling and no charge is orphaned.
- Payment times out but actually succeeded gateway-side: the retry, with the same idempotency key,
  does not double-charge.
- `saga_step_log` for a compensated saga shows the forward steps *and* the compensations, in order,
  with timestamps.
- Run 20 concurrent checkouts against stock of 10: exactly 10 succeed, 10 are cleanly rejected, final
  stock is 0, and no reservation is left `held`.

---

## Foundation D — gRPC for internal calls

Migrate service-to-service calls from REST/JSON to gRPC. External APIs stay REST.

- `proto/` with `buf.yaml`, `buf.gen.yaml`, and one `.proto` per service. `buf lint` and
  `buf breaking` in CI — breaking your own contract should fail the build, not surprise you at runtime.
- Generate into `gen/go/...`, committed so builds don't require codegen.
- Interceptors for correlation ID propagation, logging, tracing, and panic recovery — the gRPC
  equivalent of your HTTP middleware. Note the symmetry.
- Map gRPC codes to domain errors deliberately: `NotFound`, `FailedPrecondition` (out of stock),
  `AlreadyExists` (idempotent replay), `Unavailable` (retryable). Getting this wrong makes your retry
  logic wrong.
- Deadlines on **every** call: `context.WithTimeout`. gRPC propagates deadlines automatically across
  hops — verify that it does.
- These internal calls are **unauthenticated** in this phase — anything on the network can call
  `Payment.Refund`, and any process can publish to any NATS subject. Notice it and leave it:
  [Phase 3](phase-3-identity-oauth.md) fixes it with OAuth Client Credentials, per-RPC scopes, and
  NATS subject permissions.

### Acceptance criteria
- `buf generate` reproduces the committed code exactly (no diff).
- Adding a field to a message doesn't break an older client. Removing one is caught by `buf breaking`.
- A gRPC error from Inventory surfaces in Order as a typed domain error, not a string comparison.
- A 100 ms deadline on a call to a handler that sleeps 500 ms yields `DeadlineExceeded` on the client
  **and** a cancelled context in the server handler — confirm the server actually stops working.

---

## Foundation E — Distributed tracing

- OpenTelemetry SDK in every service, exporting to Jaeger.
- Trace context propagates over HTTP (gateway → services) and gRPC (service → service).
- Instrument the gateway, all handlers, all GORM queries, NATS publish/consume, and each saga step as
  its own span.
- Span attributes for `order_id`, `saga_id`, `event_id`. Errors recorded on spans, not just logged.

### Acceptance criteria
- One checkout produces **one trace** in Jaeger spanning gateway → order → inventory → payment, with
  the outbox publish and the consumer's handling of `order.confirmed` linked via the trace context.
- A failed saga's trace shows the failing span marked as error, and the compensation spans following.
- You can answer "where did the 800 ms go?" for a slow checkout by looking at the trace alone.

---

## Implementation order

1. NATS in compose; publish and consume a hello-world event with the NATS CLI before writing Go.
2. Event envelope + conventions in `pkg/events`.
3. The outbox in **one** service (Order) end to end, including the publisher goroutine and the crash
   test. Get this fully right before copying it anywhere.
4. `processed_events` dedupe helper in `pkg/events`.
5. Notification — the simplest consumer, and immediately useful for observing the event flow.
6. Inventory with locking and the expiry sweeper. Slow down here; this is the correctness core.
7. gRPC for Order → Inventory only. Keep everything else REST until that one path works.
8. The saga in Order, with persisted state and startup recovery.
9. OpenTelemetry across all services.
10. Search last — it's the most self-contained and depends on events already flowing reliably.

## Traps this phase sets for you

1. **Dual write.** Publishing to NATS inside the request handler instead of via the outbox. Works
   ~99.9% of the time, which is exactly what makes it dangerous.
2. **Non-idempotent consumers.** JetStream redelivers. Without dedupe, one order → two emails, or two
   stock decrements.
3. **Read-modify-write without a lock.** Inventory oversells under concurrency and never under manual
   testing.
4. **Reservations with no TTL.** Every abandoned cart permanently removes sellable stock.
5. **In-memory saga state.** Restart the process and the saga is gone — with money already captured.
6. **Compensating in forward order.** Refunding before releasing stock leaves an inconsistent window;
   reverse order exists for a reason.
7. **Retrying terminal failures.** A declined card retried with backoff, forever.
8. **Events carrying only IDs.** Consumers call back for details, and now they're coupled and fragile
   in exactly the way events were supposed to prevent.
9. **Search treated as a source of truth.** Someone adds a write endpoint to Search. Now there are two
   truths.
10. **`sync.WaitGroup` misuse in the publisher.** `wg.Add` inside the goroutine instead of before it —
   a classic, and `-race` will catch it.
11. **Goroutine leaks.** A consumer goroutine with no shutdown path. Watch the count on
   `/debug/pprof/goroutine` across a restart cycle.
12. **`for … range` variable capture in goroutines.** Fixed in Go 1.22+, but understand what the bug
   was — you'll read a lot of pre-1.22 code.

## Exercises

1. **Prove at-least-once.** Put a `panic()` between the NATS publish and the `published_at` update.
   Restart. Show the duplicate delivery in the consumer's logs, then show `processed_events` absorbing
   it. Write down why exactly-once delivery is impossible and what "effectively once" means.
2. **Cause an oversell deliberately.** Remove the locking clause from Inventory. Run 20 concurrent
   reservations against stock of 5. Record how much you oversold. Put the lock back and re-run. Keep
   both numbers in `docs/decisions.md`.
3. **The money test.** Kill Order between payment capture and inventory commit, 5 times in a row. Every
   time, the order must end `confirmed` with stock decremented exactly once. If it ever doesn't, your
   saga recovery is broken — and that bug is worth real money.
4. **Rebuild from nothing.** Delete the entire search index. Rebuild it purely from replayed events.
   Whatever's missing tells you which event payloads are too thin.
5. **Trace a failure.** Force a payment decline and follow the whole thing in Jaeger — forward steps,
   failure, compensations. Screenshot it; you'll want the comparison in Phase 4.
6. **Backoff by hand.** Write retry-with-exponential-backoff-and-jitter yourself, with a `context`
   deadline that actually aborts it. Then explain what jitter prevents.
7. **Watch the sweeper race.** Make the expiry sweeper and a `Commit` collide (short TTL, sleep before
   commit). What happens? Fix it. This is a genuine production bug class.
8. **Bounded worker pool.** Make one consumer process messages with N workers. Prove ordering is lost.
   Decide whether that matters for that event type, and write down why.
9. **Read the JetStream docs on ack semantics.** Explain `AckExplicit`, `max_deliver`, `ack_wait`, and
   what happens when a handler takes longer than `ack_wait`. Then trigger that case on purpose.
10. **Temporal comparison.** After the hand-written saga works, write half a page on what Temporal
    would have handled for you and what you'd give up. Decide whether Phase 5's long-running Returns saga uses it.

## Phase milestone

The Phase 1 end-to-end script still passes, plus:

- Checkout runs through the saga; a trace in Jaeger shows all steps in one view.
- Payment decline → full compensation, stock restored, order cancelled, customer emailed.
- Order killed mid-saga → resumes on restart, no lost money, no lost order.
- Notification and Search stopped for 10 minutes → orders unaffected; both fully catch up on restart.
- Search index deleted → rebuilt from events alone.
- 20 concurrent checkouts against stock of 10 → exactly 10 orders, final stock 0, zero dangling
  reservations.
- `go test -race ./...` green.

Then [Phase 3](phase-3-identity-oauth.md) — OAuth 2.0, OpenID Connect, and identity on every hop.
