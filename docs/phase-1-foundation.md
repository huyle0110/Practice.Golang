# Phase 1 — Foundation

> **Goal:** a working store. A customer registers, browses products, adds items to a cart, checks out,
> and gets a paid order — across 5 services behind an API gateway, over REST/JSON, with each service
> owning its own PostgreSQL database.
>
> No message broker, no gRPC, no saga yet. Synchronous calls only. Phase 1 is about Go and clean
> service boundaries; the distributed hard parts arrive in Phase 2 once you have something to break.

## New Go concepts in this phase

Modules and workspaces · package visibility and `internal/` · structs and pointer vs. value receivers ·
consumer-defined interfaces · error wrapping with `%w` and `errors.Is`/`As` · `context.Context`
propagation · `net/http` handlers and middleware as composition · `encoding/json` and struct tags ·
`log/slog` structured logging · graceful shutdown with `signal.NotifyContext` · table-driven tests ·
database transactions with GORM · UTC time handling.

Details and links: [go-learning-path.md](go-learning-path.md#phase-1--language-and-stdlib-fundamentals).

## Infrastructure for this phase

`deploy/docker-compose.yml` needs: one PostgreSQL container (create 5 separate databases inside it —
separate databases, shared server, which is fine locally) and one Redis container for the cart.

Port allocation — keep it consistent, you'll be curling these constantly:

| Service | Port | Database |
|---|---|---|
| gateway | 8080 | — |
| auth | 8081 | `auth_db` |
| catalog | 8082 | `catalog_db` |
| cart | 8083 | Redis + `cart_db` |
| order | 8084 | `order_db` |
| payment | 8085 | `payment_db` |

---

## Service 1 — Auth

### Responsibilities
- Register users, verify credentials, issue and refresh JWTs.
- Hash passwords with bcrypt (`golang.org/x/crypto/bcrypt`), cost 12. Never store or log a plaintext
  password, not even at debug level.
- Publish a JWKS-style public key or share a signing secret so other services validate tokens
  **locally** without calling Auth.

### Not responsible for
- Addresses, profile data, preferences (Phase 4's Customer Profile service).
- Authorisation policy beyond a coarse `role` claim. Services decide what a role may do.

### Data model — `auth_db`

`users`
| Column | Type | Notes |
|---|---|---|
| `id` | uuid PK | generate in the app, not the DB |
| `email` | text unique not null | store lowercased; unique index |
| `password_hash` | text not null | bcrypt |
| `role` | text not null | `customer` \| `admin` |
| `status` | text not null | `active` \| `disabled` |
| `created_at`, `updated_at` | timestamptz | UTC |

`refresh_tokens`
| Column | Type | Notes |
|---|---|---|
| `id` | uuid PK | |
| `user_id` | uuid not null | indexed |
| `token_hash` | text not null | hash it — a stolen DB must not yield usable tokens |
| `expires_at` | timestamptz not null | |
| `revoked_at` | timestamptz null | |

### API contract

| Method | Path | Body / Result | Errors |
|---|---|---|---|
| POST | `/v1/auth/register` | `{email, password}` → `{user_id}` | 409 email taken, 422 weak password |
| POST | `/v1/auth/login` | `{email, password}` → `{access_token, refresh_token, expires_in}` | 401 invalid credentials |
| POST | `/v1/auth/refresh` | `{refresh_token}` → new token pair | 401 expired/revoked/unknown |
| POST | `/v1/auth/logout` | `{refresh_token}` → 204 | 204 even if already revoked (idempotent) |
| GET | `/v1/auth/me` | Bearer token → `{user_id, email, role}` | 401 |

Access token: 15 minutes, claims `sub`, `role`, `exp`, `iat`, `jti`. Refresh token: 30 days, rotated
on every use (issuing a new refresh token and revoking the old one).

> **Forward note — Phase 3.** This `/login` endpoint is the OAuth "password grant" pattern, which is
> deliberately simple and deliberately on its way out. [Phase 3](phase-3-identity-oauth.md) replaces it
> with a real OAuth 2.0 / OpenID Connect authorization server (Authorization Code + PKCE, Client
> Credentials, JWKS). Build Phase 1 Auth by hand with `net/http` + bcrypt + a JWT library — not a
> session-cookie framework — so the Phase 3 upgrade is an evolution, not a rewrite. If you can, sign
> with an asymmetric key (ES256) from the start; an HS256 shared secret is the first thing Phase 3
> makes you undo.

### Acceptance criteria
- `POST /v1/auth/register` twice with the same email returns 201 then **409**, and only one row exists
  in `users`.
- Registering with `"password": "123"` returns **422** and creates no row.
- `POST /v1/auth/login` with the right password returns a token; decoding it at
  [jwt.io](https://jwt.io) shows `sub`, `role`, and an `exp` ~15 minutes out.
- Login with a wrong password returns **401** and the response body contains no hint about whether the
  email exists.
- `GET /v1/auth/me` with a token that has a tampered signature returns **401**.
- Using a refresh token twice: first call succeeds, second returns **401** (rotation works).
- `grep -ri "password" logs/` shows no plaintext password anywhere.

---

## Service 2 — Catalog

### Responsibilities
- Source of truth for products, variants (SKUs), categories, and attributes.
- Admin write endpoints (create/update/delist) and public read endpoints.
- Owns the *list price* in Phase 1. Promotions and customer-tier pricing move to Pricing in Phase 4.

### Not responsible for
- Stock levels. A product existing says nothing about availability — that's Inventory in Phase 2. In
  Phase 1, treat everything as available and note where the check will go.
- Search ranking or faceting. Simple `ILIKE` filtering is fine here; Phase 2 builds the real thing.

### Data model — `catalog_db`

`products`: `id` uuid PK, `name` text, `slug` text unique, `description` text, `category_id` uuid,
`status` text (`draft`|`active`|`delisted`), `created_at`, `updated_at`.

`variants`: `id` uuid PK, `product_id` uuid FK indexed, `sku` text unique, `attributes` jsonb
(e.g. `{"size":"M","color":"blue"}`), `price_cents` bigint, `currency` char(3), `created_at`,
`updated_at`.

`categories`: `id` uuid PK, `name` text, `slug` text unique, `parent_id` uuid null (self-referencing —
think about how you'll query a tree before you design the read endpoint).

> **Money rule for the whole project:** store integer minor units (`price_cents`) plus a currency code.
> Never `float64` for money. Ever. Write down why in your own words before moving on.

### API contract

| Method | Path | Notes |
|---|---|---|
| GET | `/v1/products?category=&q=&page=&page_size=` | paginated; return `{items, page, page_size, total}` |
| GET | `/v1/products/{id}` | includes variants; 404 if delisted or unknown |
| GET | `/v1/products/{id}/variants` | |
| GET | `/v1/variants/{sku}` | **used by Cart and Order** — must be fast and stable |
| POST | `/v1/admin/products` | admin role required |
| PATCH | `/v1/admin/products/{id}` | partial update — think about how you distinguish "field absent" from "set to empty" |
| POST | `/v1/admin/products/{id}/delist` | soft state change, never a hard delete |
| POST/PATCH | `/v1/admin/variants` | |

### Acceptance criteria
- `GET /v1/products?page=2&page_size=10` with 25 products returns exactly 10 items and `total: 25`.
- `GET /v1/products?page_size=100000` is clamped to a sane maximum (don't let a client ask for
  everything).
- A delisted product returns **404** from the public endpoint but is still visible via the admin
  endpoint.
- `POST /v1/admin/products` with a customer-role token returns **403**; with no token, **401**. Those
  are different failures and must return different codes.
- `GET /v1/variants/{sku}` returns `price_cents` as a JSON **number of cents** (e.g. `2599`), not
  `25.99`.
- Creating two variants with the same SKU returns **409**, enforced by a database unique constraint —
  not by an application-level `SELECT` first (prove you know why that check is a race).
- A `PATCH` sending only `{"name": "x"}` leaves `description` untouched.

---

## Service 3 — Cart

### Responsibilities
- Hold active carts for guests (by cart ID cookie) and logged-in users (by user ID).
- Merge a guest cart into the user's cart on login.
- Store a **price snapshot** per line item at the time of adding.
- Redis as primary store with a TTL (guest 7 days, user 30 days); Postgres only if you want persistence
  for logged-in users — decide and justify.

### Not responsible for
- Totals with discounts and tax (Pricing, Phase 4). Phase 1 sums line items and stops.
- Stock validation (Inventory, Phase 2). Leave a clearly marked seam where the call will go.

### Data model

Redis key `cart:{cart_id}`, value a JSON document:
```
{ cart_id, user_id|null, currency, items: [ {sku, product_id, name, unit_price_cents, quantity, added_at} ], updated_at }
```

Why the snapshot: if the cart stored only a SKU and looked up the price at checkout, a price change
between "add to cart" and "pay" would silently change what the customer is charged. Snapshot at add
time, then **re-validate at checkout** and tell the customer if it moved. This is the single most
important design decision in this service.

### API contract

| Method | Path | Notes |
|---|---|---|
| GET | `/v1/cart` | creates an empty cart if none exists |
| POST | `/v1/cart/items` | `{sku, quantity}` — calls Catalog for name/price; adding an existing SKU increments |
| PATCH | `/v1/cart/items/{sku}` | `{quantity}` — quantity 0 removes the line |
| DELETE | `/v1/cart/items/{sku}` | |
| DELETE | `/v1/cart` | clear |
| POST | `/v1/cart/merge` | `{guest_cart_id}` — called after login |

### Acceptance criteria
- Adding the same SKU twice results in **one** line with quantity 2, not two lines.
- `PATCH` with `quantity: 0` removes the line; the cart does not keep a zero-quantity ghost.
- `POST /v1/cart/items` with an unknown SKU returns **404** and does not create the cart line.
- Change a product's price in Catalog **after** adding it to a cart: `GET /v1/cart` still shows the
  old snapshot price. (This is correct behaviour — confirm you can explain why.)
- Merging a guest cart holding SKU-A qty 1 into a user cart holding SKU-A qty 2 yields qty 3, and the
  guest cart is deleted.
- Stop the Cart service and restart it: a cart created before the restart still exists (Redis, not
  in-memory maps).
- With Catalog **stopped**, `POST /v1/cart/items` fails within your configured timeout — it does not
  hang for 30+ seconds. Check your `http.Client` has an explicit `Timeout`.

---

## Service 4 — Order

### Responsibilities
- Create orders from a cart, own the order state machine, expose order history.
- Re-validate prices against Catalog at checkout and reject if the total moved.
- Orchestrate checkout **synchronously** in Phase 1: validate → create order `pending` → call Payment
  → mark `paid` or `payment_failed`.

### Not responsible for
- Talking to a payment gateway (that's Payment's job).
- Stock reservation (Phase 2). Write the checkout flow so a reservation step can be inserted without
  restructuring everything — you will be inserting it.

### Data model — `order_db`

`orders`: `id` uuid PK, `order_number` text unique (human-readable, e.g. `ORD-2026-000123`),
`user_id` uuid indexed, `status` text, `currency` char(3), `subtotal_cents` bigint,
`total_cents` bigint, `shipping_address` jsonb, `placed_at`, `created_at`, `updated_at`.

`order_items`: `id` uuid PK, `order_id` uuid FK indexed, `sku` text, `product_name` text (denormalised
on purpose — the order must still read correctly if the product is renamed or deleted later),
`unit_price_cents` bigint, `quantity` int, `line_total_cents` bigint.

`order_status_history`: `id`, `order_id`, `from_status`, `to_status`, `reason` text, `created_at`.
Append-only. You will be grateful for this in Phase 2 when debugging sagas.

**State machine** — implement as an explicit transition table, not scattered `if` statements:

```
pending ──> paid ──> fulfilled ──> delivered
   │          │
   │          └────> refunded
   ├──> payment_failed
   └──> cancelled
```

Any transition not in that diagram must return an error. `delivered → pending` is a bug, and your code
should say so rather than allowing it.

### API contract

| Method | Path | Notes |
|---|---|---|
| POST | `/v1/orders` | `{cart_id, shipping_address, payment_method}` → order. **Requires `Idempotency-Key` header** |
| GET | `/v1/orders` | current user's orders, paginated, newest first |
| GET | `/v1/orders/{id}` | 404 if it belongs to another user — **not** 403 (don't leak existence) |
| POST | `/v1/orders/{id}/cancel` | only valid from `pending` or `paid` |
| GET | `/v1/admin/orders?status=` | admin |

Checkout sequence for Phase 1:
1. Fetch cart from Cart service; reject if empty (**422**).
2. Re-validate each line's price against Catalog; if any changed, return **409** with the new prices.
3. Create order `pending` — order row and all item rows in **one** `db.Transaction`.
4. Call Payment `/v1/payments/charge`, forwarding the idempotency key.
5. On success: `paid`, clear the cart. On failure: `payment_failed`, leave the cart intact so the
   customer can retry.

### Acceptance criteria
- Two `POST /v1/orders` calls with the **same** `Idempotency-Key` produce **one** order and both return
  the same order ID. Verify with `SELECT count(*) FROM orders`.
- A `POST /v1/orders` with no `Idempotency-Key` returns **400**.
- Checkout with an empty cart returns **422** and creates no order row.
- Change a price in Catalog after adding to cart, then check out: returns **409** with the old and new
  price, and no order is created.
- Kill the Payment service, then check out: the order exists in `payment_failed` (or `pending` with a
  recorded failure) — **never** silently `paid`, and never a half-written order with no items.
- `POST /v1/orders/{id}/cancel` on a `delivered` order returns **409** with a message naming the
  invalid transition.
- `GET /v1/orders/{id}` for another user's order returns **404**.
- After a successful order, `GET /v1/cart` is empty.
- A table-driven test covers **every** state transition, valid and invalid, including self-transitions.

---

## Service 5 — Payment

### Responsibilities
- Own payment intents and transaction records.
- Integrate a gateway behind an interface. **Phase 1 ships a fake gateway** you control — it must be
  able to succeed, decline, time out, and fail on demand, because you need all four to test Order.
- Enforce idempotency on charges. This is the service where a duplicate request costs real money.

### Not responsible for
- Order state. Payment reports what happened; Order decides what it means.
- Storing card data. The fake gateway takes a token; a real one would too. Never a card number in your
  database — say why out loud.

### Data model — `payment_db`

`payments`: `id` uuid PK, `order_id` uuid indexed, `idempotency_key` text **unique not null**,
`amount_cents` bigint, `currency` char(3), `status` text (`pending`|`authorized`|`captured`|`failed`|`refunded`),
`gateway` text, `gateway_ref` text null, `failure_code` text null, `created_at`, `updated_at`.

`payment_events`: `id`, `payment_id`, `type`, `payload` jsonb, `created_at`. Append-only audit log —
you must be able to reconstruct what the gateway told you and when.

The unique constraint on `idempotency_key` is what actually makes charges idempotent. Doing it with a
`SELECT` before the `INSERT` is a race under concurrency; let the database reject the duplicate and
handle the constraint violation.

### API contract

| Method | Path | Notes |
|---|---|---|
| POST | `/v1/payments/charge` | `{order_id, amount_cents, currency, payment_token}` + `Idempotency-Key`. Replay returns the original result with 200 |
| GET | `/v1/payments/{id}` | |
| GET | `/v1/payments?order_id=` | |
| POST | `/v1/payments/{id}/refund` | `{amount_cents}` — partial refunds allowed; must not exceed captured |
| POST | `/v1/payments/webhooks/{gateway}` | stub in Phase 1; real signature verification in Phase 2 |

Fake gateway behaviour — drive it from the amount so tests are deterministic without extra plumbing:
amount ending in `00` succeeds; ending in `01` declines; ending in `02` sleeps past your timeout;
ending in `03` returns a 500.

### Acceptance criteria
- Two charges with the same `Idempotency-Key` produce **one** `payments` row; the second returns the
  first result with the same `payment_id`.
- Two charges with the same key sent **concurrently** (`curl … & curl … &`) still produce one row —
  the constraint violation path works, not just the happy path.
- An amount ending `01` yields status `failed` with a populated `failure_code`.
- An amount ending `02` yields a client-side timeout in Order, and the payment record ends in a
  *knowable* state — write down what you chose and why. (There is no clean answer. That's the lesson.)
- Refunding more than the captured amount returns **422**.
- Two partial refunds totalling exactly the captured amount both succeed; a third fails.
- Swapping the fake gateway for a second fake implementation requires **no** change outside the
  gateway package. If it does, your interface is in the wrong place.

---

## Service 6 — API Gateway

### Responsibilities
- Single public entry point. Route `/v1/auth/*` → auth, `/v1/products/*` → catalog, and so on.
- Validate the JWT once, then forward identity to services as trusted headers
  (`X-User-ID`, `X-User-Role`).
- Generate a correlation ID per request (`X-Correlation-ID`), forward it everywhere, log it. You will
  live inside these logs in Phase 2.
- CORS, request logging, panic recovery, per-IP rate limiting, request size limits.

### Not responsible for
- Business logic or data access. If the gateway needs a database, something has gone wrong.

### Implementation notes
`httputil.ReverseProxy` handles the forwarding — read its source, it's short and instructive. Build the
middleware chain by hand rather than reaching for a framework; the whole point is seeing that
middleware is function composition.

Services must be reachable **only** through the gateway in production. Locally they're on open ports,
which is convenient for curling directly — but never rely on the gateway having stripped a header, and
have services reject `X-User-ID` from untrusted sources.

### Acceptance criteria
- `GET :8080/v1/products` returns the same result as `GET :8082/v1/products`.
- A request without a token to a protected route returns **401** from the gateway, and the downstream
  service is never called (check its logs).
- Every response carries an `X-Correlation-ID`; the same ID appears in the gateway's logs **and** the
  downstream service's logs for one request. This is your Phase 2 lifeline — get it right now.
- A panic in a downstream handler returns **502** from the gateway, and the gateway stays up.
- A panic in the gateway's own handler returns **500** and does not kill the process.
- 200 requests in one second from one IP get rate-limited with **429** and a `Retry-After` header.
- A 10 MB request body to a JSON endpoint is rejected without being fully buffered into memory.
- Stop Catalog: `GET :8080/v1/products` returns **502/503** promptly, not a 30-second hang.

---

## Implementation order

Don't build a service at a time from scratch — build the vertical slice first, then widen.

1. **`deploy/docker-compose.yml`** — Postgres + Redis running, and you can `psql` into it.
2. **`go.work` + `pkg/`** — workspace, plus `httpx` (JSON write helpers, error responses, middleware),
   `config` (env loading), `logging` (slog setup). Keep these thin; you'll extend them constantly.
3. **Auth, end to end** — the smallest complete service, and everything else needs its tokens. Get
   graceful shutdown, migrations, health endpoints, and tests right *here*, because you're about to
   copy this shape five times.
4. **Catalog** — biggest surface area, no dependencies. Where you'll learn GORM properly.
5. **Cart** — first service that calls another service. Where you learn timeouts and typed HTTP clients.
6. **Payment with the fake gateway** — before Order, so Order has something real to call.
7. **Order** — the state machine plus the checkout orchestration. The hardest service in the phase.
8. **Gateway** — last, once you know what the routes actually are.
9. **End-to-end script** — a shell script that registers, browses, adds to cart, checks out, and
   asserts a paid order. This is your regression suite for the rest of the project.

## Traps this phase sets for you

These are real mistakes, listed so you recognise them — not so you avoid learning them. If you hit one,
sit with it before fixing it.

1. **Cart storing a price reference instead of a snapshot.** Works perfectly until a price changes
   mid-session, then quietly charges the wrong amount.
2. **Order created without a transaction.** Order row commits, item rows fail, and you have a
   phantom empty order. Find it by making the item insert fail deliberately.
3. **Idempotency via `SELECT` then `INSERT`.** Passes every single-threaded test. Fails under
   concurrency, which is exactly when duplicate charges happen.
4. **No `http.Client` timeout.** `http.DefaultClient` waits forever. One slow downstream service and
   your goroutines pile up until the process dies.
5. **`context.Context` accepted but not used.** Taking `ctx` and never passing it to the query means a
   cancelled request keeps burning a database connection.
6. **Float money.** `0.1 + 0.2 != 0.3`. Catch it now, at the schema, not after 10,000 orders.
7. **Domain types leaking HTTP.** A `domain` package importing `net/http` means your business rules
   can't be tested or reused. Notice when you're tempted.
8. **Errors swallowed at the boundary.** `if err != nil { return err }` with no context gives you
   `record not found` from six possible call sites. Wrap with `%w` and a description at each layer.
9. **Auth leaking existence.** "Email not found" vs. "wrong password" is a user-enumeration
   vulnerability. One message for both.
10. **`AutoMigrate` as your migration strategy.** Convenient for a week, then you need to rename a
    column on data you care about and there's no path back.

## Exercises

Do these; they're where the understanding lives.

1. **Watch the SQL.** Turn GORM's logger to info and check out an order. Read every query it emits.
   Count them. Find the N+1 when loading an order with its items, and fix it with `Preload`. Then
   explain what `Preload` actually generates.
2. **Break the transaction.** In order creation, deliberately return an error after inserting the order
   but before the items. Confirm via `psql` that **no** order row exists. Then remove the transaction
   wrapper and watch a phantom order appear. Put it back.
3. **Race the idempotency key.** Fire 20 concurrent identical charges with `Idempotency-Key` set. Count
   the rows. If it's more than 1, you built trap #3 — fix it with the unique constraint.
4. **Kill it mid-flight.** Add a 5-second sleep to a catalog handler, send a request, then `Ctrl+C` the
   service. Does the request complete? Now do it with a 60-second sleep and a 10-second shutdown
   timeout. Explain both outcomes.
5. **Cancel from the client.** Start a slow request, kill the curl. Prove via logs that the database
   query was cancelled. If it wasn't, your `ctx` isn't actually reaching the query.
6. **Interface seam test.** Write a unit test for order checkout with a fake Catalog client and fake
   Payment client, no network and no database. If that's hard, your dependencies are concrete where
   they should be interfaces — and you've just learned what "accept interfaces" is for.
7. **Race detector.** `go test -race ./...` across everything. Then deliberately introduce a shared
   `map` written from two goroutines and watch it get caught.
8. **Read the proxy.** Read `net/http/httputil`'s `ReverseProxy` source. Explain what `Director` does
   and why you'd use `ModifyResponse`.
9. **Write it down.** In `docs/decisions.md`, record: why integer cents, why the cart snapshots prices,
   what you decided for the payment-timeout ambiguity, and where you chose Redis over Postgres. Three
   sentences each. Phase 2 will make you revisit at least two of these.

## Phase milestone

One shell script, no manual steps, all assertions passing:

```
register → login → browse products → add 2 items to cart → checkout with idempotency key
→ order status "paid" → cart empty → order visible in GET /v1/orders
```

Then, with that script working, prove the failure paths:
- Payment declined (amount ending `01`) → order `payment_failed`, cart **still full**.
- Payment service stopped → order not `paid`, no phantom rows anywhere.
- Replay the checkout with the same idempotency key → still exactly one order.

When all three hold and `go test -race ./...` is green, Phase 1 is done. Go to
[Phase 2](phase-2-events-and-saga.md) — where you find out what synchronous checkout costs you.
