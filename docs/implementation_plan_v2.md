# UIGS Implementation Plan v2 (Go-first)

Supersedes `implementation_plan.txt` (v1.0). The product scope (SRS, architecture,
graph model, FR/NF requirements) is unchanged. What changes is **the stack**, which is
aligned to my core skills:

| Area | Stack |
|---|---|
| Core services | **Go** (Gin, gqlgen, neo4j-go-driver, pgx, amqp091-go, go-redis) |
| ML / AI only | **Python** (FastAPI, XGBoost/LightGBM, SHAP, LangGraph) |
| LLM | **Groq free tier** (hosted Llama models, OpenAI-compatible API), Gemini free tier as fallback |
| Data | PostgreSQL (audit log), Neo4j (identity graph), Redis (cache, locks, scheduler) |
| Messaging | RabbitMQ (kept; Redpanda as a later option for event replay) |
| Frontend | React + TypeScript (Next.js kept), TanStack Query, Cytoscape.js |
| Hosting | **Vercel** (frontend), **Render** (Go + Python services), managed free tiers for data (see §8) |
| Ops | Docker Compose (local), GitHub Actions, Sentry, Grafana Cloud; Kubernetes manifests kept as a portfolio extra |

Rule of thumb: **Go owns every request path and every write to a datastore.** Python
is used only where its ML ecosystem has no real Go equivalent, and sits behind an
HTTP boundary so it can be swapped or scaled on its own.

**The product ships on free tiers.** Every design choice below has to survive
services that sleep, databases that pause, and LLM rate limits. Section 8 has the
deployment plan and Section 9 the product checklist.

---

## 1. Where the repo stands today

| Piece | Current state | Plan v2 action |
|---|---|---|
| `services/ingestion` (Go/Gin, pgx, RabbitMQ) | Done: `POST /api/v1/ingest`, events in Postgres, publish to RabbitMQ, health checks | **Keep**, harden (auth, idempotency, outbox, tests) |
| `services/graph-engine` (Python/FastAPI/Strawberry/aio-pika) | Done: VC decomposition, Neo4j writes, conflict detection, GraphQL | **Port to Go** (same graph model and GraphQL contract) |
| `services/frontend` (Next.js, React Query, Cytoscape) | Partial: dashboard, graph, upload, conflicts pages | **Keep Next.js** and TanStack Query, add login + SSE |
| Link prediction, privacy features | Not started | New `services/intelligence` (Python) behind an HMAC-signed HTTP API |
| Auth (OIDC, JWT) | `users` table exists, `JWT_SECRET` env set, no middleware | Implement in Go |
| Tests | 1 Python test file, no Go tests | Table-driven Go tests + integration tests via Compose |

Why port the graph engine instead of keeping Python: it is plain I/O plumbing (consume a
queue, write Cypher, serve GraphQL), which is exactly where Go is strongest, and it lets
the two core services share models, middleware and auth code in one Go module.

---

## 2. Target architecture

```
              ┌──────────────┐  REST + SSE   ┌─────────────────────────┐
  Browser ───▶│  Frontend    │──────────────▶│ ingestion  (Go/Gin)     │──▶ PostgreSQL
              │ Next.js      │               │  auth, ingest, outbox   │      (audit + outbox)
              └──────┬───────┘               └──────────┬──────────────┘
                     │ GraphQL + SSE                    │ RabbitMQ: identity.events
                     ▼                                  ▼
              ┌──────────────────────────────────────────────────┐
              │ graph-engine (Go)                                │──▶ Neo4j
              │  consumer → decomposer → conflict detector       │──▶ Redis
              │  gqlgen GraphQL API, SSE hub                     │
              └───────────────┬──────────────────────────────────┘
                              │ HTTPS + JSON, HMAC-signed
                              ▼
              ┌──────────────────────────────────────────────────┐
              │ intelligence (Python/FastAPI)                    │──▶ Groq API (Llama)
              │  XGBoost link scorer + SHAP, LangGraph assistant │    fallback: Gemini
              └──────────────────────────────────────────────────┘
        Locally: Prometheus + Grafana via Compose. In production: Grafana Cloud + Sentry.
```

**Why HTTP/JSON instead of gRPC between services:** Render's free web services expose
a single public HTTPS port behind its proxy. A plain HTTPS call that works the same
locally and in production is simpler than making gRPC work through that proxy. The
contracts live in `api/openapi/` so they stay typed, and each request is
signed with HMAC-SHA256 plus a timestamp, so only our services can call each other.

---

## 3. Repository layout

```
UIGS/
├── go.work                         # local-only workspace (gitignored; modules use replace)
├── api/openapi/                    # typed contracts between services
│   └── intelligence.v1.yaml
├── pkg/                            # shared Go code (imported by both services)
│   ├── auth/        # JWT (HS256 pinned), service-to-service HMAC, Gin middleware
│   ├── models/      # IngestionEvent, VerifiableCredential, QueueMessage
│   ├── observability/  # slog setup, Prometheus middleware, request IDs
│   └── redisx/      # idempotency, rate limit, CAS helpers, sorted-set scheduler
├── services/
│   ├── ingestion/          # Go (existing, extended)
│   │   ├── cmd/server/main.go
│   │   ├── internal/{config,handlers,repository,queue,outbox,oidc}
│   │   └── migrations/     # golang-migrate SQL files (replaces init.sql)
│   ├── graph-engine/       # Go (rewrite of the Python service)
│   │   ├── cmd/server/main.go
│   │   ├── internal/
│   │   │   ├── consumer/   # amqp091-go consumer, manual ack, DLQ
│   │   │   ├── graph/      # neo4j client, decomposer, conflict detector, expiry
│   │   │   ├── gql/        # gqlgen schema.graphqls + resolvers
│   │   │   ├── sse/        # per-user event hub
│   │   │   └── intelclient/# HMAC-signed HTTP client to intelligence
│   │   └── gqlgen.yml
│   ├── intelligence/       # Python (new)
│   │   ├── app/{features,model,explain,assistant,api}.py
│   │   ├── training/       # dataset generation + training scripts
│   │   └── tests/
│   └── frontend/           # Next.js + TanStack Query
├── infra/
│   ├── docker/  (postgres, neo4j, rabbitmq, prometheus, grafana provisioning)
│   └── k8s/     (namespace, deployments, services, configmaps)
├── .github/workflows/ci.yml
└── data/samples/           # + vc-conflicting-dob.json, oidc-google.json
```

---

## 4. Service specifications

### 4.1 Ingestion service (Go / Gin) — keep and harden

Existing endpoints stay. Additions:

| Endpoint | Method | Notes |
|---|---|---|
| `/api/v1/auth/register`, `/api/v1/auth/login` | POST | bcrypt password hash, returns JWT (HS256, `alg` pinned, 15 min access + refresh) |
| `/auth/oidc/init?provider=google` | GET | `golang.org/x/oauth2` + `coreos/go-oidc`; state + PKCE stored in Redis (5 min TTL) |
| `/auth/oidc/callback` | GET | Verify ID token, map claims to an `OIDC` ingestion event |
| `/api/v1/ingest` | POST | Now requires JWT; `user_id` comes from the token, never the body |
| `/api/v1/events/{id}`, `/api/v1/users/me/events` | GET | Audit log, scoped to the caller |
| `/internal/v1/decisions` | POST | Graph-engine only (HMAC-signed): records a conflict resolution as a `DECISION` audit event |
| `/internal/v1/demo/reset` | POST | Nightly workflow only (HMAC-signed): records one `RESET` event that swaps the demo account's graph for the credentials it carries |
| `/metrics` | GET | Prometheus |

Key design points:

- **Auth in `pkg/auth`**: reject any token whose header `alg` is not HS256; compare
  signatures with `hmac.Equal`. Same middleware is reused by graph-engine.
- **Idempotency**: clients send `Idempotency-Key`; `SET key NX EX 86400` in Redis. A
  replay returns the original `event_id` instead of creating a duplicate.
- **Rate limiting**: Redis fixed-window counter per user (`INCR` + `EXPIRE`), 429 on breach.
- **Transactional outbox** (replaces "write to Postgres, then publish"): insert the event
  and an `outbox` row in one Postgres transaction; a relay goroutine publishes unsent rows
  with publisher confirms and marks them sent. This removes the lost-message window when
  RabbitMQ is down after the DB commit.
- **Migrations**: move `infra/docker/postgres/init.sql` into `migrations/` run by
  `golang-migrate` at startup, so schema changes are versioned.
- **VC validation**: required fields, `@context` contains the W3C v1/v2 context, issuer is a
  DID or URL, payload ≤ 1 MB. (Signature verification of `proof` is a Phase 4 item.)

### 4.2 Graph engine (Go) — port of the Python service

Same graph model (node types `User, Fragment, Credential, Claim, Context`; edges
`BELONGS_TO, DERIVED_FROM, SUPPORTS, CONTRADICTS, LIKELY_SAME, CONFIRMED_SAME,
TEMPORAL_SUCCESSOR`) and **the same GraphQL contract**, so the frontend does not change
while the port happens.

| Python file | Go replacement |
|---|---|
| `app/graph/neo4j_client.py` | `internal/graph/store.go` — `neo4j-go-driver/v5`, `ExecuteWrite` transactions, `MERGE` for idempotent writes, indexes created at startup |
| `app/graph/decomposer.py` | `internal/graph/decomposer.go` — pure function `Decompose(event) (Result, error)` that flattens `credentialSubject` into claims; DB write is a separate step (easy to unit-test) |
| `app/graph/conflict_detector.py` | `internal/graph/conflicts.go` — same-attribute/different-value → `CONTRADICTS`; value normalisation (case, whitespace, date formats) before comparing |
| `app/consumer/rabbitmq_consumer.py` | `internal/consumer/consumer.go` — `amqp091-go`, prefetch 10, manual ack, retry with backoff, dead-letter queue after 3 failures |
| `app/api/schema.py` + `resolvers.py` (Strawberry) | `internal/graphql/` — **gqlgen** (schema-first, generated types) |
| — | `internal/sse/hub.go` — `GET /api/v1/stream` pushes `graph.updated` / `conflict.detected` to the user's open tabs |

GraphQL schema (unchanged surface, plus the v1 items that were never built):

```graphql
type Query {
  identityGraph: IdentityGraph!            # user from JWT, not an argument
  node(id: ID!): GraphNode
  conflicts: [Conflict!]!
  linkSuggestions(limit: Int = 10): [LinkSuggestion!]!
  auditLog(limit: Int = 50): [IngestionEvent!]!
}
type Mutation {
  confirmLink(sourceId: ID!, targetId: ID!): Boolean!
  rejectLink(sourceId: ID!, targetId: ID!): Boolean!
  resolveConflict(conflictId: ID!, preferredClaimId: ID!, version: Int!): Conflict!
  deleteNode(id: ID!): Boolean!
}
```

Redis usage in graph-engine:

- **Graph cache**: `graph:{user}` JSON, 60 s TTL, invalidated on every write for that user.
- **Conflict resolution with versioned compare-and-set**: each conflict carries a
  `version`; `resolveConflict` uses `WATCH`/`MULTI` (or a Lua CAS script) so two tabs
  resolving the same conflict cannot both win — the loser gets a `409`-style GraphQL error.
- **Claim expiry scheduler**: VCs with `expirationDate` are added to a sorted set
  (`ZADD expiry <unix_ts> <claim_id>`); a ticker pops due items (`ZRANGEBYSCORE` +
  `ZREM` in one script) and marks claims `expired`. Durable across restarts, unlike an
  in-process timer.
- **Per-user lock** while decomposing, so two events for the same user don't race on
  conflict detection.

### 4.3 Intelligence service (Python) — new, Phase 4

Called **only by graph-engine**, over HTTPS with HMAC-signed requests
(`POST /v1/links/score`, `POST /v1/assistant/ask`), plus `/health` via FastAPI. It
holds no database credentials; the graph context it needs is sent with each request.

1. **Link prediction** (`LinkService.Score`)
   - Baseline: the weighted-Jaccard from v1 (email 0.9, phone 0.8, address 0.5, dob 0.4,
     name 0.3), kept as a fallback and as the benchmark.
   - Model: **XGBoost/LightGBM** on pair features — per-attribute exact match, Jaro-Winkler
     on names, normalised-address similarity, date distance, shared issuer, temporal gap.
   - **SHAP** values returned with every score, so the UI can say *why* two fragments look
     like the same person (fits the "user has final say" principle). At runtime they come
     from XGBoost's built-in `predict(..., pred_contribs=True)` (TreeSHAP), not the `shap`
     package, to stay inside a 512 MB free instance. `shap` is used offline for plots.
   - The trained model is a small file versioned in the repo (or a GitHub Release) and
     loaded at startup. No training happens in production.
   - Labels: synthetic matched/unmatched pairs to start, then user confirm/reject events.
   - Metrics: precision@k, recall@k, AUC-ROC, compared to the Jaccard baseline.
2. **Identity assistant** (`/v1/assistant/ask`) — **LangGraph** agent on a hosted model:
   - **Provider**: Groq free tier (a Llama model) through `langchain-groq`. Everything
     goes through one `LLMProvider` interface. On a 429 or outage it falls back to the
     Gemini free tier, so the model name and provider are config, not code.
   - **Tools**: read-only, parameterised graph queries (never free-form Cypher written
     by the LLM): "explain this conflict", "which credentials prove attribute X".
   - **Human-in-the-loop**: any suggested graph change (merge, resolve) is returned as a
     proposal; only the user's click in the UI calls the mutation.
   - **Staying inside free limits**: a per-user daily question quota in Redis, answers
     cached by (graph version, question), a token budget per request, and a clear
     "assistant is busy, try in a minute" state on 429 instead of an error.
   - **Privacy (NF-04 changes)**: identity data now leaves our infrastructure. So
     (a) the assistant is opt-in per user, (b) the prompt gets attribute names and
     *pseudonymised* values (e.g. `email: <EMAIL_1>`) unless the value is needed to
     answer, mapped back in our code, (c) prompts and answers are never logged, and
     (d) the privacy page names the provider. Check Groq's current data-retention
     terms before launch.
   - **LLM regression evals**: a small fixed question set over the sample graph, run in
     CI on a schedule (not on every push) so it doesn't eat the free quota.
3. Dropped from v1: the GNN (GraphSAGE/GAT) idea moves to "future" — not enough labelled
   data to justify it, and gradient-boosted trees + SHAP are easier to explain.

### 4.4 Frontend (React / TypeScript)

- Keep Next.js, Tailwind and Cytoscape components already built.
- Keep TanStack Query for server state. Redux Toolkit was planned but dropped: it would be
  a rewrite with no visible benefit.
- New: login/register + "Sign in with Google" pages, JWT in an httpOnly cookie, SSE
  listener that invalidates the graph and conflict queries, link-suggestion panel
  with SHAP bar chart, assistant chat panel with approve/reject buttons.
- Sensitive claim values masked by default (click to reveal).
- **Same-origin API through Vercel rewrites.** The browser only talks to the Vercel
  domain: `next.config.ts` rewrites `/api/ingest/*` and `/api/graph/*` to the Render
  URLs. Why: `*.vercel.app` and `*.onrender.com` are different sites, and browsers block
  third-party cookies, so a JWT cookie set by Render directly would not be sent. Through
  the rewrite the cookie is first-party (`HttpOnly; Secure; SameSite=Lax`), and CORS is
  no longer needed for the browser. One caveat: SSE through a rewrite is subject to
  Vercel's proxy timeouts, so the stream client reconnects automatically. If that proves
  flaky, poll every 10 s instead.
- **Cold-start UX.** On page load the app pings `/health` on every backend in parallel,
  so they wake together, and shows "Starting the demo servers (free hosting, ~1 min)…"
  instead of a spinner that looks broken.

### 4.5 Observability and CI

- **Metrics**: Prometheus format on every service (request rate/latency, queue lag,
  outbox backlog, consumer failures, Neo4j query time, LLM latency and 429 count).
  Scraped by Prometheus + Grafana locally (Compose); pushed to **Grafana Cloud free**
  in production, since nothing can scrape a sleeping Render service.
- **Errors**: **Sentry** free tier in Go, Python and Next.js, with PII scrubbing on.
- **Logs**: structured JSON (`slog`); Render's log view is enough at first.
- **GitHub Actions**: `go vet` + `golangci-lint` + `go test -race`, `ruff` + `pytest`,
  `eslint` + `tsc`, Docker build, Compose integration test job. Deployment is in §8.
- **Kubernetes** manifests in `infra/k8s/` stay as an optional portfolio piece (local
  kind cluster), not the production path.

---

## 5. Phases (revised)

| Phase | Name | Status | Scope |
|---|---|---|---|
| 1 | Foundation | ✅ Done | Go ingestion, Postgres, RabbitMQ, Compose |
| 2 | Unification | ✅ Done (Python) | Graph model, decomposition, conflicts, GraphQL |
| **2b** | **Go port + hardening** | ✅ Done | `go.work`, `pkg/`, graph-engine in Go, JWT/OIDC, outbox, migrations, Redis |
| **2c** | **Deploy the walking skeleton** | ✅ Done, live at https://uigs.vercel.app | Vercel + Render + managed data, CI/CD, demo account (§8) |
| 3 | Experience | ✅ Done | Login, SSE live updates, conflict CAS UI, masking, activity page, frontend tests |
| 4 | Intelligence | ✅ Done, one branch awaiting review | XGBoost + TreeSHAP link scorer, assistant on Groq with Gemini fallback, evals (see `docs/phase4_report.md`) |
| 5 | Product readiness | Planned | Privacy/legal pages, data export/delete, monitoring, quotas, load test (§9) |

Deploying in 2c, before the remaining features, is deliberate. Free-tier problems
(sleeping services, cookies across domains, TLS-only brokers, connection limits) show up
early, while there is little code to change. From then on every phase ships to
production as it lands.

### Phase 2b — Go port and hardening (≈ 2 weeks)

Progress: T2b.1–T2b.13 are done (PR #1, then branch `chore/phase-2b-closeout`). The Go
engine has been checked end to end against Docker Compose by `make test-e2e`:
idempotent ingest, an already-expired credential is expired on arrival and raises no
conflicts, per-user isolation, exactly one winner out of 8 concurrent resolves, an event
ingested while RabbitMQ is stopped is delivered after it restarts, and a wiped user graph
is rebuilt by `replay` with identical node ids and its conflict resolutions intact. The
Python engine is deleted.
Open: Google sign-in has no mock-provider integration test yet (T2b.9).
Decisions made along the way:
`userId` GraphQL arguments are kept for old clients but must equal the caller;
`ALLOW_ANONYMOUS_DEV` stands in for a login page locally and blocks a production boot;
the graph cache is versioned per user so a slow reader cannot restore a stale graph;
the expiry queue is rebuilt from Neo4j at startup because free Redis tiers may lose data;
expiry is also decided from the date when an event is applied, so replay does not depend
on the scheduler's timing; ingestion starts without RabbitMQ (the outbox holds events).
Conflict resolutions are `DECISION` events in the Postgres audit log: graph-engine checks
the conflict in Neo4j, records the decision through ingestion's HMAC-signed
`/internal/v1/decisions` (the `(user_id, conflict_id)` primary key picks the one winner of
concurrent clicks), then applies it; the queued event re-applies it idempotently on replay.
Node, edge and conflict ids are UUIDv5 values derived from event ids for the same reason.
This pulled the HMAC part of T4.1 forward into `pkg/auth`.

| ID | Task | Done when |
|---|---|---|
| T2b.1 | Add `go.work`, move shared models/middleware into `pkg/` | Both services build from the workspace |
| T2b.2 | `pkg/auth`: JWT issue/verify (HS256 pinned), Gin middleware; register/login endpoints | Table tests incl. `alg:none` and wrong-alg tokens rejected |
| T2b.3 | golang-migrate migrations + `outbox` table + relay goroutine | Event survives a RabbitMQ restart and is delivered once it is back |
| T2b.4 | Redis idempotency + rate limit on `/ingest` | Same `Idempotency-Key` twice → same `event_id`, one DB row |
| T2b.5 | graph-engine Go skeleton: config, Neo4j store, consumer with DLQ | Sample VC on the queue → nodes in Neo4j |
| T2b.6 | Port decomposer + conflict detector with table-driven tests | Python test cases reproduced and passing in Go |
| T2b.7 | gqlgen schema + resolvers matching the current contract | Existing frontend works unchanged against Go engine |
| T2b.8 | Redis graph cache, CAS conflict resolution, expiry scheduler | Concurrent resolve test: exactly one succeeds |
| T2b.9 | OIDC (Google) login → OIDC ingestion event | Mock-provider integration test passes |
| T2b.10 | Delete `services/graph-engine` Python code; update Compose, README, Makefile | `make up && make test-e2e` green |
| T2b.11 | Consumer reuses one AMQP connection for `Drain` (it currently dials per call) | Connection count stays ≤ 3 under load (CloudAMQP free has a 20-connection cap) |
| T2b.12 | Config accepts managed URLs: `neo4j+s://`, `amqps://`, `rediss://`, Postgres `sslmode=require` | Services boot against the cloud free tiers |
| T2b.13 | `replay` command: rebuild Neo4j from the Postgres audit log | Wiping Neo4j and replaying gives an identical graph (Neo4j becomes a rebuildable projection) |

### Phase 2c — Deploy the walking skeleton (≈ 4 days)

Deployed 2026-12-12 following `docs/deploy.md`: https://uigs.vercel.app. `make smoke` passes against
Render, the Demo reset workflow passes on GitHub, and demo sign-in and conflict resolution work on the live site.
- T2c.1: `make prod-local-up` + `make smoke` passed against Neon, AuraDB, CloudAMQP and
  Upstash (TLS everywhere; both services also start with `APP_ENV=production`).
- T2c.2: `render.yaml` with `autoDeployTrigger: checksPass`, so Render deploys only commits
  whose CI passed. That replaces the deploy hooks planned in T2c.4, and GitHub holds no Render secrets.
  Health check is `/health`: `/ready` fails while AuraDB is paused, and Render would restart a healthy process.
- T2c.3: the frontend calls same-origin `/api/v1/*` and `/graphql`, rewritten by Next.js, so the
  session cookies are first-party. "Try the demo", a session gate, sign out, conflict resolution
  wired to the mutation, and a "servers are waking up" notice for cold starts.
- T2c.4: `.github/workflows/ci.yml`: gofmt, vet, race tests (with Postgres), frontend lint and build,
  and the Compose e2e suite.
- T2c.5: covered by a test: four instances migrating one database at once all succeed at the latest
  version. The same test file runs every down migration and back up.
- T2c.6 + T2c.7: one RESET event (signed `/internal/v1/demo/reset`) carries the sample credentials;
  the graph engine swaps the demo graph in one Neo4j transaction, and replay reproduces it.
  `scripts/demo-reset.sh` runs nightly from `.github/workflows/demo-reset.yml` and, because it
  touches every data service, is also the keep-alive. Daily, not weekly: AuraDB pauses after 72 h.
- Client IPs behind Vercel → Render: the frontend vouches for the visitor IP with `PROXY_SECRET`;
  direct callers are keyed by `CF-Connecting-IP` (see `docs/deploy.md`).

| ID | Task | Done when |
|---|---|---|
| T2c.1 | Create the free data services (§8.2), store credentials only in Render/Vercel env vars | All reachable from a local `.env.production` run |
| T2c.2 | `render.yaml` Blueprint for ingestion + graph-engine (Docker, health check paths, env groups) | Fresh Render account → one click deploys both |
| T2c.3 | Vercel project for `services/frontend` with rewrites to the Render URLs | Dashboard on `*.vercel.app` loads the real graph |
| T2c.4 | CI → deploy: Actions runs tests on `main`, then calls Render deploy hooks; Vercel deploys from Git with PR previews | A red test blocks the deploy |
| T2c.5 | Migrations at ingestion startup, guarded by a Postgres advisory lock | Two instances starting together migrate once |
| T2c.6 | Demo account seeded with the sample VCs (incl. a conflicting DOB) and reset nightly by a scheduled Action | "Try the demo" works with no sign-up |
| T2c.7 | Weekly scheduled Action touches Neo4j Aura and Neon so they are not paused or deleted for inactivity | No surprise pause emails |

### Phase 3 — Experience (≈ 1.5 weeks)

| ID | Task |
|---|---|
| T3.1 | Dropped: TanStack Query already covers server state, and there is no client state that needs a store |
| T3.2 | Login/register/Google sign-in pages, protected dashboard routes |
| T3.3 | SSE stream in graph-engine + client hook → live graph refresh |
| T3.4 | Conflict panel shows "already resolved" on 409. No `version` field: a conflict only goes open → settled, and settling locks it and checks it is still open, which is the compare-and-set |
| T3.5 | Masked claim values, audit-log page |
| T3.6 | Component tests (Vitest + Testing Library) for upload, conflicts, graph |

### Phase 4 — Intelligence (≈ 2 weeks)

| ID | Task |
|---|---|
| T4.1 | HTTP contracts (OpenAPI) + HMAC request signing shared by Go client and FastAPI |
| T4.2 | Synthetic pair dataset generator + feature extraction |
| T4.3 | Train XGBoost/LightGBM offline, compare to weighted-Jaccard baseline, log metrics |
| T4.4 | `/v1/links/score` with TreeSHAP contributions; graph-engine writes `LIKELY_SAME` edges |
| T4.5 | Confirm/reject mutations feed labels back for offline retraining |
| T4.6 | `LLMProvider` (Groq primary, Gemini fallback), LangGraph assistant with read-only tools + HITL proposals |
| T4.7 | PII pseudonymisation before prompts, opt-in toggle, per-user quota + answer cache in Redis |
| T4.8 | LLM regression eval set, run on a weekly schedule in CI |
| T4.9 | VC `proof` verification (Ed25519Signature2020) in ingestion |
| T4.10 | Deploy intelligence as a third Render service; confirm it fits in 512 MB |

### Phase 5 — Product readiness (≈ 1.5 weeks)

| ID | Task |
|---|---|
| T5.1 | Grafana Cloud metrics + Sentry errors wired in all three services and the frontend |
| T5.2 | Free-quota dashboard and alerts (Render hours, Groq 429s, Upstash commands, CloudAMQP messages, Neon compute) |
| T5.3 | Uptime check on the frontend only (pinging Render would burn the shared free hours) |
| T5.4 | Landing page, privacy policy, terms, "demo data only" notice |
| T5.5 | Account self-service: export my data (JSON), delete my account (Neo4j + Postgres + Redis) |
| T5.6 | Load test (`k6`) against local Compose: 10k-node graph < 500 ms p95 (NF-01); production numbers recorded separately, since free hardware differs |
| T5.7 | Trivy image scan, `govulncheck`, Dependabot; security review of auth, HMAC, and LLM tool surface |
| T5.8 | Optional: K8s manifests on a local kind cluster for the portfolio |

---

## 6. Testing strategy

| Layer | Tooling | Key cases |
|---|---|---|
| Go unit | `go test -race`, table-driven, `httptest` | VC validation, decomposer flattening, conflict normalisation, JWT alg pinning, idempotency |
| Go integration | `testcontainers-go` (Postgres, Neo4j, RabbitMQ, Redis) | Outbox delivery after broker restart, consumer DLQ, CAS race (N goroutines resolve one conflict) |
| Python | `pytest` | Feature extraction, model beats baseline on held-out set, SHAP shape, OpenAPI contract, HMAC rejection |
| LLM | Eval set in CI | Assistant answers match expected facts; never proposes a write without HITL |
| Frontend | Vitest + Testing Library | Upload preview, conflict resolve flow, SSE-triggered refresh |
| E2E | Compose + script | Ingest VC → graph shows nodes; conflicting DOB → conflict listed → resolve |

---

## 7. Acceptance checklist

- [ ] `make up` starts the full stack locally (data stores, three services, frontend, Prometheus, Grafana)
- [ ] Public URL on Vercel; "Try the demo" works with no sign-up after a cold start
- [ ] No Python left in the request path except `intelligence`
- [ ] Every API call is authenticated; `user_id` always comes from the token
- [ ] Ingest is idempotent and survives a broker outage (outbox)
- [ ] Conflicts resolve exactly once under concurrent clicks
- [ ] Neo4j can be wiped and rebuilt from the audit log
- [ ] Link suggestions show a score and a SHAP explanation; nothing merges without user approval
- [ ] Assistant degrades gracefully on Groq 429 / outage; no raw PII in prompts or logs
- [ ] CI green on lint, unit, race and integration jobs; a failing test blocks deploy
- [ ] Monthly running cost: $0 (domain optional)
- [ ] 10k-node graph query < 500 ms p95 locally

---

## 8. Deployment (free tiers)

Limits below were checked in Dec 2026 and change often. Re-check each provider's
pricing page before relying on a number.

### 8.1 Topology

```
 Browser ──HTTPS──▶ Vercel (Next.js, Hobby)
                      │ rewrites /api/ingest/*, /api/graph/*  (first-party cookies)
          ┌───────────┴───────────┐
          ▼                       ▼
 Render: ingestion (Go)   Render: graph-engine (Go) ──HMAC HTTPS──▶ Render: intelligence (Python)
     │        │                 │        │      │                          │
     ▼        ▼                 ▼        ▼      ▼                          ▼
   Neon   CloudAMQP ─────────▶ consumer  Aura  Upstash                Groq API → Gemini fallback
 Postgres  (RabbitMQ)                   Neo4j  Redis
```

### 8.2 Where each piece runs

| Piece | Service (free tier) | Limits that shape the design |
|---|---|---|
| Frontend | **Vercel Hobby** | Non-commercial use only; fine for a portfolio. PR preview deploys come free. Rewrites to an external origin wait up to 120 s, enough for a Render cold start; APIs send `Cache-Control: no-store` so nothing per-user is cached. |
| ingestion, graph-engine, intelligence | **Render free web services** (Docker) | Sleep after 15 min with no inbound traffic, ~1 min to wake; 750 instance-hours/month shared across the workspace; 512 MB RAM; filesystem wiped on restart; no private network (services call each other over public HTTPS); SMTP ports blocked. |
| Postgres (audit log, users, outbox) | **Neon free** | Scales to zero after 5 min idle; 1 GB per project. Not Render Postgres: its free databases are deleted 30 days after creation. |
| Neo4j | **AuraDB Free** | 200k nodes / 400k relationships; paused after 72 h idle and **not** resumed by a connection (resume in the console); deleted after 30 days paused. The audit log + `replay` (T2b.13) is the backup. |
| RabbitMQ | **CloudAMQP Little Lemur** | ~1M messages/month, 20 connections, 10k queued messages; TLS (`amqps://`); instances idle for 2 months are deleted. |
| Redis | **Upstash free** | ~500K commands/month, 250 MB, TLS (`rediss://`). Cache only what pays for itself; no polling loops against Redis. |
| LLM | **Groq free tier**, Gemini free tier as fallback | Per-model RPM/TPM/daily limits; 429 when exceeded. |
| Errors / metrics | **Sentry**, **Grafana Cloud** free tiers | Sampling on; PII scrubbing on. |

### 8.3 Consequences for the code

- **Sleeping consumer.** While graph-engine sleeps, events wait in CloudAMQP (durable
  queue) and are processed when it wakes. The dashboard's first request wakes it, so the
  graph catches up within seconds of the user arriving. The UI says "processing…"
  rather than showing an empty graph.
- **No keep-alive pings to Render.** Keeping one service awake all month uses ~744 of
  the 750 shared hours and would starve the other two. We accept cold starts and design
  the UX around them (§4.4).
- **Connections are scarce.** One AMQP connection per service, a small pgx pool
  (`max_conns=4`), one Neo4j driver per process.
- **Everything is TLS.** Config takes full URLs; no hard-coded `localhost` defaults in
  production (the service refuses to start if `ENV=production` and a default secret is
  still set).
- **Statelessness.** Nothing written to local disk; the ML model ships in the image.

### 8.4 Secrets and environments

- Secrets live only in Render env groups and Vercel project env vars; `.env.example`
  documents the names. `JWT_SECRET`, `INTERNAL_HMAC_SECRET` (shared by ingestion and
  graph-engine), `INGESTION_INTERNAL_URL` (graph-engine), `GROQ_API_KEY`,
  `GEMINI_API_KEY`, the database URLs, and the Google OAuth client.
- Environments: **local** (Compose), **production** (main branch), and **Vercel
  previews** per PR pointing at production APIs with the demo account. A separate
  staging stack would double the free-tier usage, so it is skipped for now.
- Google OAuth redirect URIs are registered for `localhost` and the production domain.

### 8.5 CI/CD

1. PR: lint + unit tests + Compose integration test; Vercel builds a preview.
2. Merge to `main`: same checks; Render deploys with `autoDeployTrigger: checksPass`, so a red
   build never ships.
3. Scheduled workflows: nightly demo reset, which is also the keep-alive for Aura, CloudAMQP and
   Neon (GitHub disables schedules after 60 days without commits), and weekly LLM evals later.
4. Rollback: Render "redeploy previous", Vercel "promote previous".

---

## 9. Product checklist

| Area | What "done" means |
|---|---|
| **Onboarding** | Landing page that explains the idea in one screen; "Try the demo" (seeded account) and "Sign in with Google". |
| **Auth & sessions** | JWT in a first-party httpOnly cookie, refresh rotation, logout everywhere; `alg` pinned to HS256. |
| **Authorisation** | Every query scoped to the caller's `user_id` from the token. `node(nodeId)` checks ownership too (done in 2b: another user's node reads as missing). |
| **Abuse & cost control** | Rate limits per user and IP (Redis); upload size cap (1 MB); LLM quota per user per day; global kill-switch env var for the assistant. |
| **Privacy** | Users told to upload sample credentials only (this is a demo, not a vault); claim values masked in the UI; PII scrubbed from logs, Sentry, and LLM prompts. |
| **Data rights** | Export my data (JSON) and delete my account. The audit log is append-only, so deletion removes the user's events too and records only a tombstone (no payload). Written up in the privacy policy, with India's DPDP Act in mind. |
| **Legal pages** | Privacy policy and terms; names the third parties that process data (hosting providers, Groq/Gemini, Sentry). |
| **Reliability** | Outbox for publish, retries + DLQ for consume, idempotent writes, graph rebuild from audit log, graceful 429 handling for the LLM. |
| **Observability** | Errors in Sentry, key metrics in Grafana Cloud, a free-quota panel, uptime check on the frontend. |
| **Performance** | Cold-start UX; graph cached per user in Redis; pagination/limits on graph queries for large users. |
| **Accessibility & UX** | Keyboard navigation, colour-blind-safe graph palette (not only red/green), mobile layout for the conflict list. |
| **Docs** | README with architecture diagram, live link, demo GIF, "how it works", local setup; ADRs for the notable choices (Go port, free-tier topology, HTTP over gRPC, Groq). |
| **Security hygiene** | Dependabot, `govulncheck`, Trivy, secrets never in git, HMAC between services, CORS locked to the Vercel origin. |
