# Phase 4 — Domain Expansion and Resilience

> **Goal:** grow the domain — customer profiles, real pricing and promotions, shipping with an
> unreliable external carrier, and reviews — and make the whole system **survive being slow**. Add
> metrics, caching, circuit breakers, rate limiting, and the profiling discipline to know where time
> and memory actually go.
>
> Phases 1–3 taught you to be *correct*. This phase is about staying correct while a dependency is
> slow, flaky, or down — which, at any real scale, one of them always is.

## New Go concepts in this phase

Generics for real (a typed cache, a typed retry helper) · benchmarks with `testing.B` and
`benchstat` · `pprof` (CPU, heap, goroutine, block, mutex) · escape analysis with `-gcflags=-m` ·
`sync.Pool` (only after a profile justifies it) · `golang.org/x/sync/singleflight` · semaphores with
buffered channels or `x/sync/semaphore` · `golang.org/x/time/rate` · circuit breakers · `httptest`
fake servers that misbehave on purpose · HMAC webhook verification with `crypto/hmac` · Prometheus
metrics with `client_golang` · cursor pagination.

Details and links: [go-learning-path.md](go-learning-path.md#phase-4--performance-and-robustness).

## Infrastructure added

`deploy/docker-compose.yml` gains **Prometheus** and **Grafana**, a **fake carrier** container (a tiny
Go server you write, with configurable latency and error rate), and databases `customer_db`,
`shipping_db`, `pricing_db`, `reviews_db`.

| Service | Port | Database |
|---|---|---|
| customer | 8089 | `customer_db` |
| shipping | 8090 | `shipping_db` |
| pricing | 8091 | `pricing_db` |
| reviews | 8092 | `reviews_db` |
| fake-carrier | 9001 | — |

All new services are OAuth resource servers from day one (`pkg/authn` from Phase 3), emit events via
the outbox, and dedupe consumed events with `processed_events`.

---

## Foundation A — Metrics before resilience

You cannot tune what you cannot see. Before adding any breaker or cache:

- Every service exposes `GET /metrics` (Prometheus) on a **separate internal port**, not through the
  gateway.
- RED metrics on every HTTP and gRPC handler: request **R**ate, **E**rrors, **D**uration (histogram).
  Label by route *pattern* (`/v1/orders/{id}`), never by raw path — unbounded label cardinality will
  take Prometheus down.
- Plus: outbox backlog (`published_at IS NULL` count), consumer lag per durable, DB pool stats from
  `sql.DB.Stats()`, Go runtime metrics (goroutines, heap).
- One Grafana dashboard per service, provisioned from a file in `deploy/` so it survives `docker
  compose down -v`.

### Acceptance criteria
- p50/p95/p99 checkout latency visible in Grafana.
- Stop Notification: its consumer lag climbs on the dashboard; restart it and watch it drain.
- `curl :8080/metrics` through the gateway → **404**. Metrics are internal.

---

## Foundation B — Resilience patterns

Write these in `pkg/resilience` (technical, shared). Apply them to every outbound call.

| Pattern | Rule |
|---|---|
| **Timeouts** | Every outbound call has one, and the sum along a request path fits the caller's own budget. A 2 s gateway timeout over a 5 s downstream timeout is a bug. |
| **Retries** | Only for idempotent operations, only for retryable errors, with exponential backoff + jitter + a max attempts, and **only at one layer** — retries at three layers multiply into 27 attempts. |
| **Circuit breaker** | Per dependency. Open after N failures in a window; half-open probes; fail fast while open. Use [`sony/gobreaker`](https://github.com/sony/gobreaker) *after* writing a minimal one yourself. |
| **Bulkhead** | Cap concurrent calls per dependency with a semaphore, so a slow carrier can't consume every goroutine and DB connection the service has. |
| **Fallback** | A defined degraded answer: cached value, default, or a clear "unavailable" — decided per call site, never a silent wrong answer. |
| **Load shedding** | When saturated, reject early with **503 + `Retry-After`** instead of queuing until everything times out. |

Write a generic retry helper:
`Retry[T any](ctx context.Context, p Policy, fn func(context.Context) (T, error)) (T, error)` — that
your Phase 2 hand-written backoff becomes. The `context` deadline must abort it mid-sleep.

---

## Service 10 — Customer Profile

### Responsibilities
- Profile data that isn't identity: display name, phone, **addresses**, preferences.
- Keyed by the `sub` from Auth. Created lazily on `user.registered`.

### Not responsible for
- Credentials, login, tokens (Auth). Customer never sees a password hash.

### Data model — `customer_db`
`customers`: `user_id` uuid PK (= Auth `sub`), `display_name`, `phone`, `created_at`, `updated_at`.
`addresses`: `id`, `user_id` indexed, `label`, `line1`, `line2`, `city`, `region`, `postal_code`,
`country` char(2), `is_default` bool, `created_at`. A partial unique index enforces **at most one
default address per user** — let the database guarantee it.

### API
`GET/PATCH /v1/me/profile`, `GET/POST /v1/me/addresses`, `PATCH/DELETE /v1/me/addresses/{id}`,
`POST /v1/me/addresses/{id}/default`. All scoped to the token's `sub`; there is no `user_id` in any
path.

### Acceptance criteria
- Order **snapshots** the shipping address at checkout (same reasoning as Cart's price snapshot).
  Editing the address afterwards does not change an existing order.
- Setting a new default address unsets the old one atomically; concurrent "set default" calls never
  leave two defaults.
- `user.deleted` → profile and addresses removed; Order history keeps its snapshots. Write down what
  that means for GDPR-style erasure.

---

## Service 11 — Pricing & Promotions

Replaces Catalog's list price as the authority on **what the customer pays**. Makes saga step 2 real.

### Responsibilities
- Keep a **local copy** of list prices built from `product.created` / `product.price_changed` events.
  No synchronous call to Catalog on the hot path.
- Evaluate promotions: percentage off, fixed amount off, buy-X-get-Y, cart-threshold discounts, coupon
  codes with usage limits and per-customer limits, date windows.
- Tax: a simple rate table by country/region. (Real tax is a business; don't build a real one.)
- Issue a **price quote**: an immutable, signed-or-stored result with an `expires_at`.

### Data model — `pricing_db`
`prices` (read model): `sku`, `currency`, `list_price_cents`, `updated_from_event_id`, `updated_at`.
`promotions`: `id`, `type`, `rules` jsonb, `priority`, `stackable` bool, `starts_at`, `ends_at`,
`status`.
`coupons`: `code` unique (case-insensitive), `promotion_id`, `max_uses`, `used_count`,
`per_customer_limit`.
`coupon_redemptions`: `coupon_code`, `user_id`, `order_id` **unique**, `redeemed_at`.
`quotes`: `id`, `user_id`, `lines` jsonb, `subtotal_cents`, `discount_cents`, `tax_cents`,
`total_cents`, `applied_promotions` jsonb, `expires_at`.

### API
| RPC / Route | Notes |
|---|---|
| `POST /v1/pricing/quote` (and gRPC `Quote`) | `{lines, coupon_code?, address_country}` → quote with line-level breakdown |
| gRPC `RedeemCoupon` | `{quote_id, order_id}` — called by the saga; idempotent on `order_id` |
| gRPC `ReleaseCoupon` | compensation |
| admin CRUD for promotions and coupons | `admin` scope |

The saga now prices via a quote: Order requests a quote, stores `quote_id` and totals on the order, and
Payment charges `total_cents` from the quote. The cart shows a quote; checkout re-quotes and tells the
customer if the total changed.

### Acceptance criteria
- A coupon with `max_uses = 100`, 1,000 concurrent checkouts using it: **exactly 100** succeed. Do it
  with a conditional `UPDATE … SET used_count = used_count + 1 WHERE code = ? AND used_count <
  max_uses` and check rows affected — then explain why that's correct without `FOR UPDATE`.
- A saga that fails after redeeming the coupon releases it; `used_count` goes back down exactly once.
- Promotion evaluation is a **pure function** of (cart, promotions, customer, now) with no I/O —
  table-tested with at least 20 cases including stacking and priority conflicts.
- An expired quote cannot be used for checkout.
- Catalog changes a price; within seconds Pricing's quote reflects it. Stop Catalog: Pricing still
  quotes from its local copy.
- Rounding: write down your rule (per line or per total, banker's or half-up), and prove the line
  discounts always sum to the total discount.

---

## Service 12 — Shipping

The service that depends on something you don't control.

### Responsibilities
- Rate quotes from the carrier for the checkout page.
- Create a shipment when `order.confirmed` arrives; buy a label from the carrier.
- Receive tracking **webhooks** from the carrier; emit `shipment.dispatched`, `shipment.delivered`,
  `shipment.exception`.

### The fake carrier
Write it yourself (`deploy/fake-carrier/`): endpoints for rates, labels, and a webhook sender.
Env-configurable **latency distribution**, **error rate**, **timeout rate**, and a "down" switch. It
signs webhooks with HMAC-SHA256 over the raw body plus a timestamp header.

### Data model — `shipping_db`
`shipments`: `id`, `order_id` **unique**, `status`, `carrier`, `service_level`, `tracking_number`,
`label_url`, `address_snapshot` jsonb, `created_at`, `updated_at`.
`tracking_events`: `id`, `shipment_id`, `carrier_event_id` **unique**, `status`, `occurred_at`,
`raw` jsonb.

### Resilience requirements
- Rate quotes: 800 ms timeout, circuit breaker, bulkhead of 20. **Fallback:** a flat-rate table, with
  the response marked `estimated: true`. Checkout must never fail because the carrier is slow.
- Label purchase: asynchronous, retried with backoff, idempotency key = `order_id`. A failure past the
  retry budget goes to a manual queue with an alert, not a crash loop.
- Webhooks: verify HMAC with `hmac.Equal` over the **raw body** (read it before decoding JSON),
  reject timestamps older than 5 minutes (replay protection), dedupe on `carrier_event_id`, return
  2xx fast and process asynchronously.
- Out-of-order webhooks: `delivered` can arrive before `in_transit`. The status machine must not go
  backwards.

### Acceptance criteria
- Carrier at 50% errors and 2 s latency: checkout p99 stays under 1.5 s and every checkout succeeds
  with estimated rates. The breaker's state is visible in Grafana.
- Carrier fully down for 5 minutes: orders keep confirming; labels queue; when it comes back, all
  labels are bought, **once each**.
- A webhook with a bad signature → **401**; with a valid signature but 10-minute-old timestamp →
  **401**; the same valid webhook five times → one tracking event.
- `shipment.dispatched` → Notification emails the customer.

---

## Service 13 — Reviews

### Responsibilities
- Product reviews and ratings by **verified purchasers only**.
- Moderation states; helpful votes; aggregate rating per product.

### Data model — `reviews_db`
`purchase_eligibility` (read model): `user_id`, `sku`, `order_id`, `delivered_at` — built from
`shipment.delivered` / `order.*` events. **No synchronous call to Order** to check eligibility.
`reviews`: `id`, `product_id`, `user_id`, `rating` 1–5, `title`, `body`, `status`
(`pending`|`published`|`rejected`), `created_at`; unique `(product_id, user_id)`.
`review_votes`: `review_id`, `user_id`, `helpful` bool; PK `(review_id, user_id)`.
`product_ratings`: `product_id` PK, `count`, `sum`, `avg` — maintained incrementally.

### API
`GET /v1/products/{id}/reviews?cursor=&sort=`, `POST /v1/products/{id}/reviews`,
`POST /v1/reviews/{id}/votes`, admin moderation. Use **cursor pagination** (keyset on
`(created_at, id)`), not `OFFSET` — and measure the difference on 1 M rows.

### Events
Emits `review.published` (with the new aggregate) → Search updates `rating_avg`.

### Acceptance criteria
- A user who hasn't received the product → **403**. After `shipment.delivered`, the same request
  succeeds.
- A second review for the same product by the same user → **409** from the unique constraint.
- Voting twice changes the vote, doesn't add one.
- 1,000 concurrent votes on one review leave `product_ratings` exactly consistent with a
  `COUNT(*)` recomputation.
- Page 5,000 of reviews via cursor is as fast as page 1. Via `OFFSET` it isn't — record both timings.

---

## Foundation C — Caching

- **Catalog product reads**: Redis cache-aside with a TTL, invalidated by `product.updated` events.
  Wrap it in a generic `Cache[K comparable, V any]` interface with a Redis and an in-memory
  implementation.
- **Stampede protection**: when a hot key expires, 500 concurrent requests must produce **one** DB
  query — use `singleflight`. Prove it with the SQL logger.
- **JWKS** is already a cache (Phase 3) — note that it has the same stampede problem on unknown `kid`.
- Decide per cache: what staleness is acceptable, and what happens if Redis is down (it must degrade
  to the database, not to errors).

### Acceptance criteria
- Change a product price → the cached product reflects it within your stated staleness bound.
- Stop Redis → product reads still work (slower), and `/readyz` reports degraded, not dead.
- 500 concurrent requests on a cold key → exactly 1 database query.

---

## Foundation D — Rate limiting by identity

Phase 3 gave every request a `client_id` and `sub`. Now the gateway rate-limits by them, not just by IP:
token bucket per `client_id` and per `sub` (`golang.org/x/time/rate` in-process, then a Redis-backed
limiter so multiple gateway replicas share limits). Separate, stricter limits for `/login` and
`/oauth2/token`.

### Acceptance criteria
- Two gateway instances behind one port share a single limit per user.
- Exceeding the limit → **429** with `Retry-After`; other users are unaffected.

---

## Foundation E — Profiling and performance

Rules: **measure, change one thing, measure again**. No optimisation without a benchmark or profile
that says it matters.

- `net/http/pprof` on the internal port in every service.
- Benchmarks for the promotion engine, JSON encoding of the product listing, and token validation.
  Compare runs with [`benchstat`](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat).
- Read `go build -gcflags=-m` output for your hot path and explain at least three escapes.

---

## Implementation order

1. Foundation A — metrics and dashboards for existing services.
2. `pkg/resilience` — timeouts audit, generic retry, minimal breaker, bulkhead.
3. Customer Profile (smallest; unblocks address snapshots).
4. Pricing & Promotions; plug the quote into the saga.
5. Fake carrier, then Shipping with all resilience requirements.
6. Reviews.
7. Caching with `singleflight`.
8. Identity-based rate limiting.
9. Profiling exercises.

## Traps this phase sets for you

1. **Retry storms.** Retries at gateway, service, and client layers multiply. One layer retries.
2. **Retrying non-idempotent calls.** Retrying "buy label" without an idempotency key buys two labels.
3. **Timeout longer than the caller's.** The caller gave up; you're still burning resources for nobody.
4. **Breaker per request instead of per dependency.** A breaker that never accumulates failures never
   opens.
5. **Cache without invalidation story.** "We'll set a TTL" — and serve a wrong price for that TTL.
6. **High-cardinality metric labels.** `user_id` as a label will OOM Prometheus.
7. **Optimising without a profile.** `sync.Pool` sprinkled everywhere, making code worse and not faster.
8. **Webhook verified after JSON parsing.** Re-serialised JSON doesn't match the signed bytes.
9. **Coupon limit checked with `SELECT` then `UPDATE`.** The oversell bug from Phase 2, in a new costume.
10. **`OFFSET` pagination on big tables.** Fine at 100 rows, a full scan at 1 M.
11. **Synchronous calls for data you could own.** Reviews calling Order to check purchases couples
    their uptime. Build a local read model from events.

## Exercises

1. **Write a circuit breaker.** 80 lines, closed/open/half-open, with a table test driven by a fake
   clock. Then read `gobreaker`'s source and list what you missed.
2. **Find the bottleneck.** Load the product listing endpoint, take a 30 s CPU profile, and find the
   top 3 functions. Fix one. Show the before/after with `benchstat`.
3. **Find a leak.** Introduce a goroutine leak in the Shipping consumer (a goroutine blocked on a
   channel nobody reads). Find it from `/debug/pprof/goroutine?debug=2` alone.
4. **Escape analysis.** Pick one hot function, read `-gcflags=-m`, make one allocation disappear, and
   prove it with `-benchmem`.
5. **Stampede.** Remove `singleflight`, expire a hot key under load, count DB queries. Put it back.
6. **Timeout budget.** Draw the timeout of every hop for checkout. Find at least one place where an
   inner timeout exceeds an outer one, and fix it.
7. **Chaos afternoon.** Carrier at 90% errors, Redis stopped, Notification stopped. Place 100 orders.
   Every one must succeed or fail cleanly. Write down what degraded and how a customer would notice.
8. **Generics, honestly.** You wrote `Cache[K,V]` and `Retry[T]`. Write half a page: where did
   generics clearly help, and where would an interface or plain code have been simpler?

## Phase milestone

The Phase 3 milestone still passes, plus:

- Checkout uses a real quote with promotions and tax; coupon limits hold under 1,000 concurrent
  checkouts.
- Carrier 50% failing → checkout unaffected, labels eventually bought exactly once.
- Delivered orders unlock reviews; ratings flow to Search via events.
- Grafana shows RED metrics, breaker state, outbox backlog and consumer lag for every service.
- Redis down → system degraded, not broken.
- At least two performance improvements justified by profiles and `benchstat`.
- `go test -race ./...` green.

Then [Phase 5](phase-5-scale-and-data.md) — scale, operations, and the data platform.
