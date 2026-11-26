# Phase 3 — Identity: OAuth 2.0 and OpenID Connect

> **Goal:** turn Auth from "an endpoint that checks a password and mints a JWT" into a standards-based
> **OAuth 2.0 Authorization Server and OpenID Connect Provider**. Then use it everywhere: browsers log
> in with Authorization Code + PKCE through the gateway, services call each other with Client
> Credentials and scopes, every service validates tokens locally, and users can sign in with an
> external provider.
>
> Phase 1's `/v1/auth/login` is the Resource Owner Password Credentials pattern, which OAuth 2.1 removes.
> Phase 2's gRPC calls and NATS subjects have no identity at all: anything on the network can call
> `Payment.Refund`. This phase fixes both. Build the problem's solution by hand once, so that later you
> understand exactly what Keycloak, Ory Hydra, or Auth0 are doing for you.

> ⚠️ **A hand-built authorization server is a learning tool, never a production one.** In a real
> system you would run a proven product (Keycloak, Ory Hydra, Zitadel, Authentik) or a hosted IdP. The
> last exercise in this phase is writing down exactly why.

## Read before writing code

Read these in order and keep them open. OAuth is a pile of specs, and the security lives in the
details you skip.

| Spec | Read | Why |
|---|---|---|
| [RFC 6749](https://www.rfc-editor.org/rfc/rfc6749) — OAuth 2.0 | §1, §2, §3, §4.1, §4.4, §5, §6, §10 | The four roles, the grants, the token endpoint, the security section |
| [RFC 7636](https://www.rfc-editor.org/rfc/rfc7636) — PKCE | all (it's short) | Why a stolen authorization code is useless without the verifier |
| [RFC 9700](https://www.rfc-editor.org/rfc/rfc9700) — OAuth 2.0 Security BCP | §2, §4 | The current rules: PKCE everywhere, exact redirect matching, no implicit/password grants |
| [OAuth 2.1 draft](https://datatracker.ietf.org/doc/draft-ietf-oauth-v2-1/) | skim the diff from 6749 | What the industry already treats as mandatory |
| [OpenID Connect Core 1.0](https://openid.net/specs/openid-connect-core-1_0.html) | §2, §3.1, §5.3 | ID tokens, `nonce`, UserInfo — identity layered on top of OAuth |
| [RFC 8414](https://www.rfc-editor.org/rfc/rfc8414) / [OIDC Discovery](https://openid.net/specs/openid-connect-discovery-1_0.html) | §3 | `/.well-known/openid-configuration` |
| [RFC 7517](https://www.rfc-editor.org/rfc/rfc7517) — JWK | §4, §5 | The JWKS document your services fetch |
| [RFC 9068](https://www.rfc-editor.org/rfc/rfc9068) — JWT access tokens | all | `typ: at+jwt`, required claims, how a resource server validates |
| [RFC 8725](https://www.rfc-editor.org/rfc/rfc8725) — JWT BCP | §2, §3 | Every JWT attack you're about to defend against |
| [RFC 7009](https://www.rfc-editor.org/rfc/rfc7009) / [RFC 7662](https://www.rfc-editor.org/rfc/rfc7662) | §2 of each | Revocation and introspection |
| [RFC 8252](https://www.rfc-editor.org/rfc/rfc8252) — native apps | §7.3, §8 | Loopback redirect for your CLI client |
| [OAuth 2.0 for Browser-Based Apps](https://datatracker.ietf.org/doc/draft-ietf-oauth-browser-based-apps/) | §6.1 (BFF) | Why the browser never holds tokens in this design |

Before writing any Go, draw two sequence diagrams by hand in `docs/decisions.md`: Authorization Code +
PKCE (browser → gateway → auth → gateway → services) and Client Credentials (order → auth → inventory).
If you can't draw them, you can't debug them.

## New Go concepts in this phase

`crypto/ecdsa` / `crypto/rsa` / `crypto/ed25519` key generation and signing · `crypto/rand` for
tokens · `crypto/sha256` + `encoding/base64.RawURLEncoding` for PKCE · `crypto/subtle` constant-time
comparison · `net/url` for building and *exactly* matching redirect URIs · cookies (`Secure`,
`HttpOnly`, `SameSite`) · `html/template` for login and consent pages · CSRF tokens ·
`golang.org/x/oauth2` and `clientcredentials` as a client · a concurrency-safe JWKS cache
(`sync.RWMutex`, background refresh, `singleflight` on cache miss) · gRPC `PerRPCCredentials` and auth
interceptors · injecting a clock interface so expiry logic is testable.

Details and links: [go-learning-path.md](go-learning-path.md#phase-3--identity-and-security).

**Library policy for this phase.** Use a library for **cryptography** (signing/verifying JWS) — never
hand-roll that: [`github.com/go-jose/go-jose/v4`](https://github.com/go-jose/go-jose) or
[`github.com/golang-jwt/jwt/v5`](https://github.com/golang-jwt/jwt). Use
[`golang.org/x/oauth2`](https://pkg.go.dev/golang.org/x/oauth2) on the **client** side and
[`github.com/coreos/go-oidc/v3`](https://github.com/coreos/go-oidc) to verify *external* ID tokens.
Write the **protocol** yourself: authorize, token, PKCE checks, code storage, refresh rotation, scopes,
consent. Do not use Fosite, Hydra, or authboss to run the flows for you — that's the part you're here
to learn.

## Infrastructure added

`deploy/docker-compose.yml` gains:
- [`mock-oauth2-server`](https://github.com/navikt/mock-oauth2-server) (pin a version) — a local
  OIDC provider that plays "Google" so you can build social login without registering a real app or
  needing internet. Later, optionally, swap in a real Google or GitHub OAuth app.
- NATS server config with **accounts/users per service** (see Foundation F).

No new databases: Auth's `auth_db` grows. No new ports.

---

## Concepts — the four roles in this system

| OAuth role | In this project |
|---|---|
| **Resource Owner** | The customer (or admin) |
| **Client** | `storefront-bff` (the gateway acting for the browser), `shop-cli` (a CLI you write), and each backend service when it calls another |
| **Authorization Server** | `auth` service |
| **Resource Server** | Catalog, Cart, Order, Payment, Inventory, … — every API that accepts an access token |

And the token types — know which is for whom:

| Token | Format | Audience | Lifetime | Used for |
|---|---|---|---|---|
| Access token | JWT (`typ: at+jwt`), signed ES256 or RS256 | a resource server (`aud`) | 5–15 min | calling APIs |
| Refresh token | opaque random 256-bit, stored **hashed** | the authorization server only | 30 days, rotated | getting new access tokens |
| ID token | JWT | the **client** (`aud = client_id`) | ~5 min | telling the client who logged in. **Never** sent to an API |
| Authorization code | opaque random, stored hashed | the token endpoint | 60 s, single use | exchanging for tokens |

---

## Foundation A — Asymmetric signing and JWKS

Do this first, before any flow changes: it's a pure upgrade to Phase 1 and everything else depends on it.

- Auth signs access tokens with an **asymmetric** private key (ES256 recommended). Services hold only
  public keys. If Phase 1 used an HS256 shared secret, this is where you feel why that was a problem:
  every service that can *verify* a token could also *mint* one.
- Every token header carries a `kid`. Auth publishes current public keys at
  `GET /.well-known/jwks.json` and discovery metadata at `GET /.well-known/openid-configuration`.
- `signing_keys` table: `kid` PK, `alg`, `public_jwk` jsonb, `private_key` (encrypted at rest with a
  key from env — note in `decisions.md` that production would use a KMS), `status`
  (`next`|`active`|`retired`), `created_at`, `activated_at`, `retired_at`.

**Key rotation protocol** — this is the interesting part:
1. Generate key B with status `next`. Publish it in JWKS alongside active key A. Keep signing with A.
2. Wait at least one JWKS cache TTL, so every service has B cached.
3. Promote B to `active`; A stays in JWKS as `retired` for verification.
4. After the maximum access-token lifetime, remove A from JWKS.

### Acceptance criteria
- `curl :8081/.well-known/jwks.json` returns public keys only. `grep` the response for `"d"` (the
  private part of a JWK): absent.
- Discovery document lists `issuer`, `authorization_endpoint`, `token_endpoint`, `jwks_uri`,
  `scopes_supported`, `code_challenge_methods_supported: ["S256"]`, and `grant_types_supported`
  **without** `password` or `implicit`.
- A full rotation runs while a load script makes authenticated calls every 50 ms: **zero** 401s.

---

## Foundation B — Every service is a resource server

Write token validation **once**, in `pkg/authn` (shared *technical* code, so it belongs in `pkg/`), as
HTTP middleware and as a gRPC unary interceptor.

Validation rules, every one mandatory (RFC 9068 §4, RFC 8725):
1. Parse the header. `alg` must be in an **allowlist** (`ES256`). Reject `none`. Reject `HS256` — the
   algorithm-confusion attack signs with your *public* key as an HMAC secret.
2. `typ` must be `at+jwt` — so an ID token can't be replayed as an access token.
3. Look up `kid` in a cached JWKS. Unknown `kid` → refresh the cache **once** (rate-limited,
   `singleflight`-guarded), then fail.
4. Verify the signature.
5. `iss` equals the configured issuer exactly.
6. `aud` contains **this service's** identifier (e.g. `https://api.shop.local/orders`).
7. `exp`, `nbf`, `iat` with a small leeway (≤ 60 s). Time comes from an injected clock.
8. Put a typed `Principal{Subject, ClientID, Scopes, Roles}` into `context` with an unexported key.

Then authorisation is a **separate** step: `RequireScope("orders:write")` middleware, plus resource
ownership checks in the service layer ("this order belongs to `sub`"). Authentication says who you are;
authorisation says what you may do. Don't merge them.

**Gateway change.** Phase 1's gateway validated the JWT and forwarded `X-User-ID`. Now the gateway
forwards the access token and **each service validates it itself**. The network is no longer a trust
boundary. Remove the trusted-header path entirely and note the change in `decisions.md`.

### Scopes for this system

| Scope | Granted to |
|---|---|
| `openid profile email` | OIDC clients |
| `catalog:read` / `catalog:write` | everyone / admins |
| `cart:write`, `orders:read`, `orders:write` | customers via the storefront |
| `inventory:reserve`, `inventory:adjust` | Order service / admins |
| `payment:charge`, `payment:refund` | Order service only |
| `admin` | admin users, and only via an admin client |

### Acceptance criteria
- A token with `alg: none` → **401**. A token re-signed with HS256 using the public key as the secret
  → **401**. Test both in `pkg/authn` as table cases.
- An **ID token** presented as a Bearer token → **401** (wrong `typ`, wrong `aud`).
- A token minted for `aud=catalog` sent to Order → **401**.
- A valid customer token calling `POST /v1/admin/products` → **403** (authenticated, not authorised).
- An expired token → **401** with `WWW-Authenticate: Bearer error="invalid_token"` (RFC 6750 §3).
- Customer A requests customer B's order by ID → **404** (not 403 — don't confirm it exists).
- Stop Auth entirely: services keep validating tokens for as long as their JWKS cache is warm. **No
  service calls Auth per request.**

---

## Foundation C — Client Credentials for service-to-service calls

Every backend service that calls another is an OAuth **confidential client**.

- `oauth_clients` table: `client_id` PK, `client_secret_hash` (null for public clients), `name`,
  `type` (`public`|`confidential`), `redirect_uris` text[], `grant_types` text[],
  `allowed_scopes` text[], `allowed_audiences` text[], `token_endpoint_auth_method`, `created_at`.
  Seed clients in a migration; secrets come from env.
- `POST /oauth2/token` with `grant_type=client_credentials`, client authenticated by HTTP Basic
  (`client_secret_basic`). Requested scopes must be a subset of `allowed_scopes`. No refresh token is
  issued for this grant — read §4.4.3 and explain why.
- The Order service's gRPC clients get credentials via `golang.org/x/oauth2/clientcredentials` wrapped
  as `credentials.PerRPCCredentials`. Tokens are cached and refreshed before expiry — the
  `TokenSource` does this, so read its source and understand how `ReuseTokenSource` stays
  concurrency-safe.
- Inventory and Payment require the right scope per RPC: `Reserve` needs `inventory:reserve`,
  `Refund` needs `payment:refund`.

**On whose behalf?** A saga step triggered by an event has no user present — client credentials is the
only option, and the `order_id` in the request is the business context. When a user *is* present and a
downstream service needs to know who, you have two choices: forward the user's token (wrong audience)
or use [Token Exchange, RFC 8693](https://www.rfc-editor.org/rfc/rfc8693). Implement exchange only as
a stretch goal; write the trade-off in `decisions.md` either way.

### Acceptance criteria
- `grpcurl` calling `Inventory.Reserve` with no token → `Unauthenticated`. With an `order-service`
  token lacking `inventory:reserve` → `PermissionDenied`.
- Catalog's client (no `payment:*` scopes) requesting `scope=payment:refund` → `invalid_scope`.
- 1,000 checkouts hit the token endpoint **at most a handful of times** — tokens are cached, not
  fetched per call. Prove it from Auth's logs.
- Wrong client secret → `401` with `{"error":"invalid_client"}`; the response time is the same as for
  an unknown `client_id` (no timing oracle — `crypto/subtle`, or always run the hash).

---

## Foundation D — Authorization Code + PKCE, login, and consent

The main flow. Users authenticate **at Auth**, never at a client.

### Endpoints

| Method | Path | Purpose |
|---|---|---|
| GET | `/oauth2/authorize` | validate request → show login if no SSO session → show consent if needed → redirect with `code` and `state` |
| GET/POST | `/login` | HTML form (`html/template`), CSRF token, rate-limited, generic error message |
| GET/POST | `/consent` | "`shop-cli` wants: read your orders" — skip for first-party clients, record in `consents` |
| POST | `/oauth2/token` | `grant_type=authorization_code` — verify code, client, `redirect_uri`, PKCE |
| POST | `/oauth2/revoke` | RFC 7009 |
| POST | `/oauth2/introspect` | RFC 7662, for confidential clients only |
| GET | `/oauth2/userinfo` | OIDC; requires an access token with `openid` |
| GET | `/oauth2/logout` | end the SSO session; RP-initiated logout with `post_logout_redirect_uri` |

### Data model additions — `auth_db`

`authorization_codes`: `code_hash` PK, `client_id`, `user_id`, `redirect_uri`, `scopes` text[],
`code_challenge`, `code_challenge_method`, `nonce`, `auth_time`, `expires_at`, `consumed_at` null.

`sso_sessions`: `id_hash` PK, `user_id`, `auth_time`, `amr` text[], `expires_at`, `revoked_at`.
This is Auth's *own* cookie session — distinct from any client's session.

`consents`: `user_id`, `client_id`, `scopes` text[], `granted_at`, `revoked_at`; unique on
`(user_id, client_id)`.

`refresh_tokens` (extended from Phase 1): add `client_id`, `scopes`, `family_id`, `parent_id`.

### Rules for `/authorize` — order matters

1. Unknown `client_id`, or `redirect_uri` not **exactly** equal to a registered one → show an error
   page. **Do not redirect.** Redirecting to an unvalidated URI is an open redirector.
2. Everything else invalid (`response_type` ≠ `code`, missing `code_challenge`, method ≠ `S256`,
   unknown scope) → redirect back to the *validated* `redirect_uri` with `error=` and the `state`.
3. `state` is opaque to Auth and returned unchanged. `nonce` is stored and copied into the ID token.

### Rules for the code exchange

- Codes are **single use**. Consume atomically: `UPDATE … SET consumed_at = now() WHERE code_hash = ?
  AND consumed_at IS NULL AND expires_at > now()` and check rows affected — or `SELECT … FOR UPDATE`.
  A `SELECT` then `UPDATE` without a lock is the same race as Phase 1's idempotency trap.
- A code presented a **second** time means it was stolen: revoke every token issued from it
  (RFC 6749 §4.1.2).
- `redirect_uri` must equal the one used at `/authorize`. The client must match. The PKCE verifier
  must hash to the stored challenge.

### Refresh token rotation with reuse detection

Each refresh issues a new refresh token in the same `family_id` and revokes the old one. If a
**revoked** refresh token is ever presented, someone else has a copy: revoke the **entire family** and
force re-login. Wrap the check-and-rotate in one transaction with a row lock — two concurrent refreshes
with the same token must not both succeed.

### Acceptance criteria
- Full flow with `curl` and a browser: `/authorize` → login → redirect with `code` → token exchange →
  access + refresh + ID token.
- Wrong `code_verifier` → `invalid_grant`. Missing `code_challenge` at `/authorize` → error redirect.
  `code_challenge_method=plain` → rejected.
- `redirect_uri=https://evil.example` → error page, **no redirect**. `redirect_uri` with an extra path
  segment or query parameter → also rejected (exact match, not prefix).
- Exchange the same code twice: second call → `invalid_grant`, **and** the tokens from the first call
  stop working.
- 20 concurrent exchanges of one code: exactly **one** succeeds.
- Use a refresh token, then reuse the old one: `invalid_grant`, and the *new* one is now revoked too.
- Login with wrong password: same page, same message, same timing as an unknown email.
- `POST /login` without the CSRF token → **403**.
- 10 failed logins for one account in a minute → throttled (per account *and* per IP; explain why
  each alone is insufficient).

---

## Foundation E — The gateway as a Backend-for-Frontend (BFF)

The browser never sees an access or refresh token.

1. Browser hits `GET /bff/login` on the gateway. Gateway creates PKCE verifier + `state` + `nonce`,
   stores them in a short-lived server-side record keyed by an `HttpOnly` cookie, and redirects to
   `/oauth2/authorize`.
2. Auth redirects back to `GET /bff/callback?code=…&state=…`. Gateway checks `state`, exchanges the
   code as the **confidential** client `storefront-bff`, verifies the ID token (signature, `aud`,
   `nonce`), and stores tokens server-side (Redis) keyed by a new session ID.
3. Browser gets one cookie: `__Host-session=<id>; Secure; HttpOnly; SameSite=Lax; Path=/`.
4. On each API call, the gateway looks up the session, refreshes the access token if near expiry
   (watch for concurrent refreshes from parallel browser requests — one refresh per session at a
   time), and forwards `Authorization: Bearer …` downstream.
5. `POST /bff/logout` revokes the refresh token at Auth, deletes the session, and redirects to Auth's
   logout.

Then build the **public** client: `shop-cli login` opens the browser to `/authorize` with a loopback
redirect `http://127.0.0.1:<random-port>/callback` (RFC 8252), runs a one-shot `http.Server` to catch
the code, exchanges it with PKCE and no secret, and stores the tokens in the user's config dir. This is
a great Go exercise: a server whose whole lifetime is one request, plus `context` and shutdown.

### Acceptance criteria
- Browser devtools: no token in `localStorage`, `sessionStorage`, JS-readable cookies, or any response
  body. Only the `HttpOnly` session cookie.
- Tamper with `state` on the callback → login rejected.
- Leave the browser idle past the access-token lifetime, click something: it works (silent server-side
  refresh), and Auth's logs show one refresh, not one per request.
- `shop-cli login` then `shop-cli orders list` works without ever typing a password into the CLI.
- The Phase 1 end-to-end script is rewritten to log in via the authorization code flow (drive the login
  form with `curl` and a cookie jar, or use `shop-cli`). `/v1/auth/login` is **deleted**.

---

## Foundation F — Identity across the async boundary

Phase 2's events and NATS subjects need identity too.

- **Never put a token in an event.** A consumer may process it hours later, long after the token
  expired, and the event log becomes a store of credentials. Events carry facts like `user_id`, not
  proof of identity.
- **Broker-level authorisation.** Give each service its own NATS user (NKey or user/password from
  env) with subject permissions: only Payment may publish `ecom.payment.>`, only Order may publish
  `ecom.order.>`, Notification may subscribe but publish nothing. Read
  [NATS authorization](https://docs.nats.io/running-a-nats-service/configuration/securing_nats/authorization).
- Auth now emits events through its own outbox (Phase 2 pattern): `user.registered`,
  `user.email_verified`, `user.disabled`, `user.deleted`.
- On `user.disabled`: Auth revokes all refresh tokens and SSO sessions in the same transaction as the
  status change. Access tokens remain valid until `exp` — that's the price of local validation. Measure
  it, then decide your access-token TTL with that number in front of you.

### Acceptance criteria
- Connect to NATS as `notification` and try to publish to `ecom.payment.captured` → permission
  violation.
- Register a user → Notification sends a welcome email via `user.registered`, through the outbox.
- Disable a user: refresh fails immediately; API calls with their existing access token fail within
  one access-token TTL; you can state the exact maximum window.

---

## Foundation G — Social login (Auth as an OAuth *client*)

Now Auth plays the other role: a client of an external OpenID Provider.

- "Sign in with Mock-Google" on the login page → Auth redirects to `mock-oauth2-server` with its own
  `state`, `nonce`, and PKCE → callback → exchange with `golang.org/x/oauth2` → verify the ID token with
  `go-oidc` (issuer, audience, nonce, expiry) → find or create the local user → continue the *original*
  `/authorize` request that was in progress.
- `federated_identities`: `id`, `user_id`, `provider`, `provider_subject`, `email`,
  `email_verified`, `linked_at`; **unique on `(provider, provider_subject)`**.
- Identify users by `(provider, sub)`, never by email alone. Auto-linking to an existing local account
  by email is an account-takeover bug if the provider's email isn't verified — and debatable even if it
  is. Decide your linking policy and write it down.
- Stretch: add GitHub. It's OAuth 2.0 but **not** OIDC — no ID token, you call its user API instead.
  Write down what you lose.

### Acceptance criteria
- First social login creates a user + federated identity; the second finds the same user.
- Two providers returning the same email do not silently merge into one account (unless your written
  policy says so, and you can defend it).
- Tamper with the ID token from the mock provider (change `aud` or `nonce`) → login fails.
- Stop `mock-oauth2-server`: password login still works; social login fails with a friendly error and
  the Auth service stays healthy.

---

## Implementation order

1. Read the specs. Draw both sequence diagrams in `docs/decisions.md`.
2. **Foundation A** — asymmetric keys, `kid`, JWKS, discovery. Phase 1 login still works, now signing
   with ES256.
3. **Foundation B** — `pkg/authn` middleware + gRPC interceptor with the full validation table. Turn
   it on in every service; remove trusted headers from the gateway.
4. **Foundation C** — client registry and `client_credentials`; secure Order → Inventory/Payment gRPC.
5. **Foundation F (NATS part)** — per-service NATS users and subject permissions.
6. **Foundation D** — `/authorize`, login/consent pages, codes, PKCE, refresh families. Test with
   `curl` before any client exists.
7. `shop-cli` public client with loopback redirect.
8. **Foundation E** — gateway BFF; rewrite the end-to-end script; delete `/v1/auth/login`.
9. OIDC: ID token, `userinfo`, `nonce`, logout.
10. **Foundation G** — social login against `mock-oauth2-server`.
11. Key rotation under load (Foundation A acceptance).
12. Auth events via outbox; `user.disabled` handling.

## Traps this phase sets for you

1. **Prefix-matching redirect URIs.** `https://shop.local/cb` "matches" `https://shop.local/cb.evil.com`
   or `/cb/../../steal`. Exact string match, always.
2. **Redirecting before validating the client and `redirect_uri`.** Turns `/authorize` into an open
   redirector that phishing pages will love.
3. **Accepting `alg` from the token.** Trusting the header's algorithm is how `none` and HS256
   confusion attacks work. Allowlist on the verifier side.
4. **Using the ID token as an access token.** Different audience, different purpose. `typ` and `aud`
   checks catch it.
5. **No `aud` check.** A token for Catalog works against Payment. Every resource server checks it is
   the audience.
6. **Storing refresh tokens or codes in plaintext.** A DB leak becomes a full account takeover. Hash
   them, like Phase 1 did.
7. **Non-atomic code redemption.** Same lost-update race as stock reservation — two exchanges both win.
8. **Skipping `state` (or `nonce`).** Login CSRF: an attacker logs the victim into the attacker's
   account. Demonstrate it in Exercise 4.
9. **Tokens in the browser.** XSS reads `localStorage`. The BFF exists so there's nothing to steal.
10. **Calling Auth on every request** (introspection per call). You've rebuilt the single point of
    failure that JWTs were meant to remove. Introspection is for opaque tokens and admin tools.
11. **Linking accounts by email.** Account takeover via an unverified email at some other provider.
12. **Long-lived access tokens to "avoid refresh complexity".** Revocation then takes hours. Short
    access, rotated refresh.
13. **Logging tokens.** `Authorization` headers, `code`, and `refresh_token` must be redacted in your
    slog middleware. `grep` for them.

## Exercises

1. **PKCE by hand.** Implement the S256 transform and table-test it against the test vector in
   [RFC 7636 Appendix B](https://www.rfc-editor.org/rfc/rfc7636#appendix-B). Then explain, in two
   sentences, what attack PKCE stops that `client_secret` doesn't for a public client.
2. **Forge tokens.** Write a small Go program that produces (a) an `alg: none` token, (b) an HS256
   token signed with your public key bytes, (c) a validly signed token with `aud` for another service,
   (d) an ID token. Point each at Order. All four must fail, each for the reason you predicted.
3. **Steal a code.** Capture an authorization code from a redirect, then try to exchange it from a
   different "client" without the verifier. Then remove the PKCE check, succeed, and put it back.
4. **Login CSRF.** Disable the `state` check in the BFF. Craft a link that logs a victim into *your*
   account. Re-enable it. Write down why this matters for a shop (saved addresses, order history).
5. **Refresh race.** Fire two refreshes with the same token concurrently. Without the row lock, both
   succeed and you have two live families. With it, exactly one does. Keep both results in
   `decisions.md`.
6. **Rotate under fire.** Run k6 or a Go load loop against an authenticated endpoint while performing
   key rotation. Then deliberately skip step 2 of the protocol and count the 401s.
7. **Revocation window.** Disable a user mid-session and measure how long their access token keeps
   working. Set the TTL to 1 minute and 1 hour and compare Auth's token-endpoint load. Choose, and
   justify.
8. **Read real implementations.** Read the token endpoint of [Ory Fosite](https://github.com/ory/fosite)
   and compare it to yours. List three things it handles that you didn't.
9. **Swap the provider.** Point every service at [Keycloak](https://www.keycloak.org/) (Docker) instead
   of your Auth for one afternoon. How much code changed? If the answer is "config only", your
   resource servers are standards-based — that's the goal.
10. **Write the production verdict.** Half a page in `decisions.md`: what would you run in production
    instead of your Auth service, what you'd keep (your resource-server middleware), and why.

## Phase milestone

The Phase 2 milestone still passes, plus:

- The end-to-end script logs in through Authorization Code + PKCE via the BFF. The password-grant
  endpoint no longer exists.
- Every service rejects requests without a valid, correctly-scoped, correctly-audienced token — over
  HTTP **and** gRPC.
- Service-to-service calls carry client-credentials tokens; Payment refuses `Refund` from anyone but
  Order.
- NATS rejects publishes outside a service's own subjects.
- Social login works against the mock provider, with a written account-linking policy.
- Key rotation under load produces zero errors.
- All forged tokens from Exercise 2 are rejected. `go test -race ./...` green.

Then [Phase 4](phase-4-domain-expansion.md) — more domain, and making it survive being slow.
