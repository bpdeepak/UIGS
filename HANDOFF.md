# Handoff - 2026-12-03 - Phase 2b (Go port + hardening) built, tested and pushed; e2e check and Python removal pending

## Goal
Turn UIGS (Unified Identity Graph System; repo `bpdeepak/UIGS`, local `C:\Users\Deepak\Desktop\UIGS`)
into a resume-grade, deployable product on the owner's stack: Go, Python FastAPI, Redis,
Postgres, Neo4j, RabbitMQ, GraphQL, React/Redux Toolkit, LangGraph, Docker/K8s,
GitHub Actions, Prometheus/Grafana.

Session arc (all in session `86c04730-640c-4a8a-98e5-ac1a1e31f137`):
1. **Clone + re-plan** → wrote `docs/implementation_plan_v2.md` (stack table, architecture,
   service specs, phases 2b/2c/3/4/5, testing, acceptance, §8 deployment, §9 product checklist).
2. **"Start 2b"** → ported the Python/Strawberry graph engine to Go (T2b.1, T2b.5–7).
3. **Deployment requirement** → LLM via free tiers (Groq/Gemini), not local; frontend on Vercel,
   backends on Render. Plan updated with Neon (Postgres), AuraDB Free (Neo4j), CloudAMQP
   (RabbitMQ), Upstash (Redis), Phase 2c (deploy, T2c.1–7), §8/§9.
4. **"Finish 2b"** → T2b.2–4, T2b.8–9, T2b.11–13 implemented (details below).
5. Security-review finding (Google-link account pre-hijacking) fixed.
6. **"Commit and push, not one big commit"** → 13 conventional commits pushed to
   `origin/feat/phase-2b-go-port`.

End product of Phase 2b: two hardened Go services sharing a `pkg` module, JWT/OIDC auth,
user-scoped data, transactional outbox, idempotent/rebuildable Neo4j projection, Redis
cache/limits/expiry, production-config guards that make free-tier deploy (Phase 2c) safe.

## Current state
**Branch:** merged to `main` via PR https://github.com/bpdeepak/UIGS/pull/1 (merge commit
`2bc3587`, 2026-12-03). `feat/phase-2b-go-port` still exists. Only `HANDOFF.md` is uncommitted.
After the first push, a security review led to four more commits: fail-closed `APP_ENV` (unset = production),
compose ports on 127.0.0.1, no trusted proxies by default (`TRUSTED_PROXIES`/`CLIENT_IP_HEADER`),
per-email login limit, `MANUAL_PROCESSING` dev-only + max 100, uploaded VCs can't use Google issuer /
`OIDCCredential`, credentials store `source_type`/`issuer_verified`.

**Works (verified by `go vet ./...` + `go test ./... -count=1` in all three modules):**
- `pkg/` (`github.com/uigs/pkg`):
  - `models/` — `VerifiableCredential`, `QueueMessage`, `SourceType` (`SourceTypeVC/OIDC/MANUAL`).
  - `httpx/` — Logger, Recovery, `CORS(allowedOrigins)` (answers OPTIONS with 204 itself).
  - `envx/` — `String/Int/Bool`, `ValidateProduction` (secrets ≥32 chars, no "change_me",
    no localhost, TLS schemes: https/rediss/amqps/neo4j+s/bolt+s, postgres `sslmode=require`+).
  - `auth/` — HS256 JWT (`NewTokens` needs ≥32-byte secret), `Require` middleware
    (Bearer header or `uigs_access` cookie), `UserID(ctx)`, optional `AnonymousUserID`.
  - `redisx/` — `Connect`, fixed-window `RateLimiter`, `Idempotency` (Begin/Complete/Abort).
- `services/ingestion/` (`github.com/uigs/ingestion`, port 8081):
  - Migrations embedded (`internal/migrations/sql/000001..000004`), run on startup
    (golang-migrate, pgx5, advisory lock). 000004 seeds demo user
    `a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11` / `demo@uigs.dev`.
  - Outbox: event + outbox row in one tx (`CreateEventWithOutbox`); kick-driven relay
    (`internal/outbox/relay.go`), publisher confirms + lazy reconnect.
  - Auth: `/api/v1/auth/{register,login,demo,refresh,logout,me}`; refresh tokens opaque,
    SHA-256 stored, rotated per family, reuse revokes family; Google OIDC
    `/auth/oidc/google/{login,callback}` (state+nonce+PKCE in `uigs_oidc` cookie), disabled
    with a warning if `GOOGLE_CLIENT_ID` unset.
  - Ingest: auth required, user-scoped reads (404 for others' events), OIDC events rejected
    on `/ingest` (only callback creates them), `Idempotency-Key`, per-user rate limit,
    1 MB body cap, `/ready` checks.
  - `server replay [--user id]` subcommand re-enqueues audit log via outbox.
- `services/graph-engine/` (`github.com/uigs/graph-engine`, port 8082):
  - `internal/graph/` decomposer, conflict detection (normalised values), Neo4j `Store`
    (Apply in one tx, idempotent on `event_id`, user-node write lock, returns `CredentialID`),
    `NodeByID(user,node)` scoped, `ResolveConflict` CAS (`ErrConflictNotFound/ErrNotInConflict/ErrAlreadyResolved`),
    `ExpireCredential`, `ExpiringCredentials`; `Processor` with `Hooks{GraphChanged, CredentialStored}`.
  - `internal/consumer/` one shared AMQP conn, retries w/ backoff header `x-uigs-retries`, DLQ `graph.engine.dlq`.
  - `internal/gql/` gqlgen; user from token; `userId` arg must equal caller else `FORBIDDEN`;
    `resolveConflict` → false if missing, `ALREADY_RESOLVED` / `BAD_USER_INPUT` error codes.
  - `internal/server/` `/graphql` + `/process` behind auth, `/playground` only if enabled.
  - `internal/cache/` versioned per-user graph cache (60s), `internal/expiry/` ZSET + Lua pop, 60s ticker, reconcile at startup.
  - `internal/config/` on envx with production validation.
- Root: `docker-compose.yml` (redis added, `init.sql` mount removed, shared dev `JWT_SECRET`,
  `ALLOW_ANONYMOUS_DEV=true`, `REDIS_URL=redis://redis:6379/0` for both), Makefile targets
  `login-demo`, `replay`, `rebuild-graph`; README updated; sample
  `data/samples/vc-conflicting-dob.json` (DOB 1995-06-16 vs 1995-06-15, already expired).

**Not verified / half-done:**
- **No end-to-end run.** Docker Desktop was not running
  (`failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine`).
  Neo4j Cypher (store.go), Postgres repository SQL, AMQP and real Redis have only been
  exercised through fakes/miniredis. `docker compose config -q` passes.
- **T2b.10 not done:** Python graph-engine files still present
  (`services/graph-engine/app/`, `main.py`, `requirements.txt`, `pyproject.toml`, `tests/`).
  Gate: remove only after e2e passes.
- Unverified acceptance checks from plan: "event survives RabbitMQ restart", "concurrent
  resolve: exactly one succeeds", "wipe + replay gives identical graph", OIDC with a mock provider.
- Intermediate commits are not individually buildable (split by whole files; e.g. commit 2
  removes ingestion models that commit 8 rewrites). Tip of branch builds and passes tests.
- Frontend unchanged: no login page yet (that's why `ALLOW_ANONYMOUS_DEV` exists); graphql
  client doesn't send credentials (`credentials: 'include'`) yet — needed once anon is off.
- `infra/docker/postgres/init.sql` still in repo but unreferenced (migrations own schema).

## Decisions made
- **Go for both backend services** (resume stack); Python stays for Phase 4 AI (FastAPI/LangGraph).
- **`go.work` gitignored + `replace github.com/uigs/pkg => ../../pkg`** → Docker builds with
  `GOWORK=off` from repo root (build context `.`); `.dockerignore` keeps context small.
- **Hand-rolled HS256 JWT, alg pinned** instead of a JWT lib → tiny surface, no `alg:none`/confusion.
  Rejected: RS256/JWKS (overkill for two services sharing a secret).
- **httpOnly cookies + Vercel rewrites** (plan) so cookies stay first-party; Bearer also accepted for curl.
- **Opaque rotating refresh tokens with family reuse detection**, stored hashed.
- **Transactional outbox, kick-driven (no polling)** → no lost events, and Neon can scale to zero.
  At-least-once; graph engine dedupes on `event_id`.
- **Neo4j is a projection of the Postgres audit log** → `replay` is the backup (AuraDB Free has none).
- **User-node `SET u.last_event_at` write lock** serialises same-user applies → conflicts not missed.
  Plus unique constraint `user_node_id_unique` (drops old `user_node_id` index first; Neo4j refuses both).
- **CAS resolve via `SET r.lock_token = randomUUID()` then re-read `resolved`** in one tx.
- **Keep `userId` GraphQL args** (frontend sends them) but require == caller. Rejected: silently ignoring (confusing) or removing (breaks dashboard).
- **Versioned cache keys (`graphver:{user}` INCR)** instead of DEL → slow reader can't restore stale graph.
- **Expiry: Redis ZSET + atomic Lua pop + startup reconcile from Neo4j** → safe across replicas and Redis data loss. Date-only expiry = valid through that day (UTC). Expired claims excluded from new conflict detection.
- **Redis optional**: missing/unreachable → limits, idempotency, cache, expiry off with warnings; rate limiter fails open.
- **Redis DB 0 for both services** (Upstash free only has db 0); key prefixes don't collide (`rl:`, `idem:`, `graph:`, `graphver:`, `expiry:`).
- **Google link to existing email clears `password_hash` and revokes refresh tokens** (pre-hijacking fix). Trade-off: legit password users then sign in with Google only; proper fix later = email verification at registration. Access tokens live ≤15 min (not revocable).
- **HTTPS+HMAC between services instead of gRPC** (plan); SHAP via XGBoost `pred_contribs`; PII pseudonymised before LLM calls (plan, Phase 4).
- Free-tier facts driving design: Render sleeps after 15 min idle (~1 min wake, 750 h/workspace, 512 MB), Render Postgres expires 30 days (→ Neon), Neon 100 CU-h/1 GB/5-min suspend, AuraDB Free 200k nodes/400k rels/72 h pause, CloudAMQP ~1M msgs/month & 20 conns (→ one AMQP connection reuse), Upstash 500K commands/month (→ cheap 2-command patterns).

## Next steps
1. Start Docker Desktop, then from `C:\Users\Deepak\Desktop\UIGS`: `make up` (or `docker compose up -d --build`), watch `make logs-ingestion` / `make logs-graph-engine` for migration + Neo4j schema + consumer start.
2. `make seed` → expect events accepted and a DOB conflict; `make test-graphql`; check `make neo4j-stats`; check the expired sample credential gets `status: 'expired'` within ~60s (Neo4j browser :7474).
3. Exercise: resolve the conflict twice (second → `ALREADY_RESOLVED`); `make rebuild-graph` and compare node/edge counts; `docker restart uigs-rabbitmq` mid-ingest and confirm outbox delivers; `curl -X POST :8081/api/v1/auth/demo` then call with Bearer and `ALLOW_ANONYMOUS_DEV=false`.
4. Fix whatever the Cypher/SQL turns up (store.go queries are untested against a real Neo4j 5.15).
5. T2b.10: `git rm -r services/graph-engine/app services/graph-engine/main.py services/graph-engine/requirements.txt services/graph-engine/pyproject.toml services/graph-engine/tests`; optionally drop `infra/docker/postgres/init.sql`; update README/plan progress note; commit.
6. (Done: PR #1 merged.) Work continues on a new branch off `main`.
7. Phase 2c (deploy): T2c.1–7 in `docs/implementation_plan_v2.md` — Vercel frontend with rewrites, Render services, Neon/AuraDB/CloudAMQP/Upstash, GitHub Actions CI, cold-start "wake all backends" UX. Frontend login page + `credentials: 'include'` before turning anon off.

## Gotchas
- **`APP_ENV` fails closed**: `go run` without `APP_ENV=development` refuses to start (dev JWT secret rejected). Compose sets it.
- **Shell guard hook** (`claude-forge/global/hooks/guard-shell.mjs`) blocks any Bash command whose text contains "shutdown" (even inside a heredoc writing Go code: `srv.Shutdown`). Write such files with the Write tool.
- A Bash call reading `.env.example` was denied by permissions — avoid that file.
- **No cgo/gcc on this Windows box** → `go test -race` fails; run tests without `-race`.
- **Python not on PATH** → use Edit/sed for text edits.
- **gqlgen must run from the module root**: `cd services/graph-engine && go tool gqlgen generate` (running from `internal/gql` nested output into `internal/gql/internal`). Generated field names are `ClaimAId`/`ClaimBId`.
- **gopls diagnostics are often stale** in this workspace (e.g. "models.User undefined", "redis not in go.mod", wrong arg counts) while `go build`/`go test` pass. Trust the compiler.
- `pgx.BeginFunc` rolls back if the callback returns an error → to commit side effects (family revocation, outbox progress) set a flag and return nil, then return the error after commit.
- Relay initial backoff must be `min(1s, maxBackoff)` or tests with tiny backoff hang.
- `auth.NewTokens` rejects secrets <32 bytes; the old compose default `default_jwt_secret_change_me` (28 chars) would crash startup — now `dev_only_jwt_secret_change_me_0123456789`.
- Neo4j 5.15 in compose → avoid `CALL (x) { }` scoped-subquery syntax (5.23+).
- CRLF warnings on commit (`LF will be replaced by CRLF`) are harmless (Windows autocrlf).
- Global rules: conventional commits, never mention Claude/AI or add Co-Authored-By (a hook blocks it), commit only when asked, never force-push main.

## How to resume
```powershell
cd C:\Users\Deepak\Desktop\UIGS
git switch main; git pull
git log --oneline -14
```
- Read `docs/implementation_plan_v2.md` (Phase 2b table + progress note, §8 deployment, §9 checklist) and `README.md`.
- Recreate the workspace file if missing (gitignored): `go work init ./pkg ./services/ingestion ./services/graph-engine`
- Verify: in each of `pkg`, `services/ingestion`, `services/graph-engine` run `go vet ./...; go test ./... -count=1`
- Start Docker Desktop, then `make up`, `make seed`, `make test-graphql`.
- `claude --resume 86c04730-640c-4a8a-98e5-ac1a1e31f137`
