# Unified Identity Graph System (UIGS)

A user-centric identity management platform that represents digital identity as a time-evolving knowledge graph. UIGS ingests fragmented identity data from multiple sources, unifies them, and enables users to reason about, manage, and selectively disclose their identity.

## 🏗️ Project Status

**Current Phase:** 4 - Intelligence, on a branch awaiting review (see `docs/phase4_report.md`)

| Phase | Name | Status |
|-------|------|--------|
| 1 | Foundation (Infrastructure + Ingestion) | ✅ Complete |
| 2 | Unification (Graph Engine) | ✅ Complete |
| 2b | Go port + hardening (auth, outbox, Redis) | ✅ Complete |
| 2c | Deploy (Vercel, Render, managed free tiers) | ✅ [Live](https://uigs.vercel.app) ([guide](docs/deploy.md)) |
| 3 | Experience (sign-in, live updates, masking, activity, tests) | ✅ Complete |
| 4 | Intelligence (link scoring, assistant, evals) | ✅ Built, on a branch |

## 🚀 Quick Start

### Prerequisites

- Docker 24.x+
- Docker Compose 2.x+
- Go 1.26+ (for local development and the e2e tests)
- Git

### 1. Clone and Configure

```bash
git clone https://github.com/bpdeepak/UIGS.git
cd UIGS
```

`docker-compose.yml` has development defaults for every setting, so no `.env` is
needed locally. To override one (for example `JWT_SECRET`), put it in `.env`.

### 2. Start Services

```bash
# Start all services
make up

# Or using docker compose directly
docker compose up -d
```

### 3. Verify Setup

```bash
# Check health
curl http://localhost:8081/health

# Test ingestion
make test-api

# Full end-to-end checks (ingest, conflicts, isolation, broker outage, rebuild)
make test-e2e
```

## 📁 Project Structure

```
.
├── docker-compose.yml          # Container orchestration
├── Makefile                    # Development commands
├── .env.example                # Environment template
│
├── docs/                       # Documentation
│   ├── abstract.txt            # Project abstract
│   ├── introduction.txt        # Detailed introduction
│   ├── literature_survey_extended.txt  # 25-paper survey
│   ├── srs.txt                 # Software Requirements (IEEE 830)
│   ├── architecture_design.txt # System architecture
│   ├── project_phase_plan.txt  # 4-phase roadmap
│   └── implementation_plan.txt # Detailed specs
│
├── services/
│   ├── ingestion/              # Go Ingestion Service ✅
│   │   ├── cmd/server/         # Entry point
│   │   └── internal/           # Core packages
│   ├── graph-engine/           # Go Graph Engine ✅
│   │   ├── cmd/server/         # Entry point
│   │   └── internal/           # graph, consumer, gql, cache, expiry
│   └── frontend/               # Next.js Dashboard (Phase 3)
│
├── pkg/                        # Shared Go module (auth, models, env, Redis helpers)
├── tests/e2e/                  # End-to-end tests against the Compose stack
│
└── data/
    └── samples/                # Sample VCs for testing
```

## 🔌 API Reference

### Ingestion Service (Port 8081)

| Endpoint | Method | Auth | Description |
|----------|--------|------|-------------|
| `/health` | GET | – | Liveness |
| `/ready` | GET | – | Readiness (Postgres, RabbitMQ) |
| `/api/v1/auth/register` | POST | – | Create an account (`email`, `password` 10–72 chars) |
| `/api/v1/auth/login` | POST | – | Log in; sets `uigs_access` / `uigs_refresh` cookies |
| `/api/v1/auth/demo` | POST | – | Log in as the seeded demo user |
| `/api/v1/auth/refresh` | POST | refresh cookie | Rotate the refresh token, issue a new access token |
| `/api/v1/auth/logout` | POST | refresh cookie | Revoke the session |
| `/api/v1/auth/me` | GET | ✔ | Current user |
| `/auth/oidc/google/login` | GET | – | Google sign-in (when `GOOGLE_CLIENT_ID` is set) |
| `/api/v1/ingest` | POST | ✔ | Ingest a VC; optional `Idempotency-Key` header |
| `/api/v1/events` | GET | ✔ | List your events |
| `/api/v1/events/:id` | GET | ✔ | One of your events (404 for anyone else's) |

"Auth ✔" means a valid access token, sent as the `uigs_access` cookie or an
`Authorization: Bearer` header. In local Docker, `ALLOW_ANONYMOUS_DEV=true`
treats tokenless requests as the demo user until the dashboard has a login page.
Production refuses to start with it on.

### Graph Engine (Port 8082)

| Endpoint | Method | Auth | Description |
|----------|--------|------|-------------|
| `/health` | GET | – | Liveness |
| `/ready` | GET | – | Readiness (Neo4j, RabbitMQ) |
| `/graphql` | GET/POST | ✔ | GraphQL API, always scoped to the caller |
| `/process` | POST | ✔ | Drain pending queue messages (dev helper) |
| `/playground` | GET | – | GraphQL playground (off in production) |

The intelligence service (Phase 4) listens on 8083: `/health` is open, and
`/v1/links/score` and `/v1/assistant/ask` are HMAC-signed calls only graph-engine
makes. See `services/intelligence/README.md`.

### GraphQL Queries

```graphql
# Get your identity graph (the user comes from the token)
{ identityGraph { nodeCount edgeCount nodes { nodeType properties } } }

# Get your unresolved conflicts
{ conflicts { conflictId attribute claimAId claimAValue claimBId claimBValue } }

# Resolve one; a second attempt fails with code ALREADY_RESOLVED
mutation { resolveConflict(conflictId: "...", preferredClaimId: "...") }

# Suggested links between your own credentials, best first, with an explanation
{ linkSuggestions(limit: 5) { pairId score contributions { feature value weight } } }

# Answer a suggestion; a second answer fails with code ALREADY_DECIDED
mutation { confirmLink(sourceId: "...", targetId: "...") }
mutation { rejectLink(sourceId: "...", targetId: "...") }

# Ask about your graph; proposals come back but nothing is applied
mutation { askAssistant(question: "Which date of birth should I keep?") { answer provider proposals { kind conflictId preferredClaimId note } } }
```

### Rebuilding the graph

Postgres is the audit log and Neo4j is a projection of it. Applying an event
is idempotent on `event_id`, so the graph can always be rebuilt:

```bash
make rebuild-graph   # wipe Neo4j and the graph cache, then re-publish every stored event
make replay          # re-publish only (duplicates are skipped)
```

Conflict resolutions survive a rebuild too. Resolving a conflict records a
`DECISION` event in the audit log (graph-engine calls ingestion's
`/internal/v1/decisions`, signed with `INTERNAL_HMAC_SECRET`), and node ids are
derived from event ids, so the replayed decision finds the same conflict.

### Ingest Credential

```bash
curl -X POST http://localhost:8081/api/v1/ingest \
  -H "Content-Type: application/json" \
  -d '{
    "source_type": "VC",
    "payload": {
      "@context": ["https://www.w3.org/2018/credentials/v1"],
      "type": ["VerifiableCredential"],
      "issuer": "did:example:university",
      "issuanceDate": "2024-01-01T00:00:00Z",
      "credentialSubject": {
        "name": "John Doe",
        "degree": "Computer Science"
      }
    }
  }'
```

**Response:**
```json
{
  "event_id": "uuid",
  "status": "accepted",
  "message": "Credential ingested successfully",
  "created_at": "2024-12-31T18:00:00Z"
}
```

## 🛠️ Development

### Local Development

```bash
# Start infrastructure only (Postgres, Neo4j, RabbitMQ, Redis)
make dev

# Run a Go service locally (same pattern for services/graph-engine)
cd services/ingestion
APP_ENV=development ALLOW_ANONYMOUS_DEV=true REDIS_URL=redis://localhost:6379/0 go run ./cmd/server
```

Ingestion applies its own database migrations on startup. Redis is optional:
without it, rate limits, idempotency keys, the graph cache and credential
expiry are switched off with a warning.

**`APP_ENV` fails closed.** Only `development` or `test` get the local defaults.
Unset or any other value means production, which refuses to start with the
built-in secrets, localhost URLs, non-TLS connections, `ALLOW_ANONYMOUS_DEV` or
`MANUAL_PROCESSING`. Docker Compose sets `APP_ENV=development` and binds every
port to `127.0.0.1`.

| Setting | Service | Purpose |
|---------|---------|---------|
| `MANUAL_PROCESSING` | graph engine | Enables `processPendingEvents` and `/process` (dev only, max 100 per call) |
| `TRUSTED_PROXIES` | ingestion | Comma-separated proxy IPs/CIDRs whose `X-Forwarded-For` is believed; empty by default |
| `CLIENT_IP_HEADER` | ingestion | Header the host overwrites with the real client IP (set only if the platform guarantees it) |
| `PROXY_SECRET` | ingestion, frontend | Shared secret that lets the frontend vouch for the visitor IP it forwards (see `docs/deploy.md`) |

Credentials carry `source_type` and `issuer_verified` (true only for Google
sign-in events). Uploaded VCs may not use a sign-in provider's issuer or the
`OIDCCredential` type.

### Available Commands

```bash
make help       # Show all commands
make up         # Start all services
make down       # Stop all services
make logs       # View logs
make build      # Build images
make clean      # Remove containers and volumes
make test       # Run unit tests
make test-e2e   # End-to-end tests against the running stack
make test-api   # Test API with curl
make seed       # Ingest sample credentials (includes a date-of-birth conflict)
make login-demo # Print a demo access token for curl
make rebuild-graph  # Rebuild Neo4j from the audit log
make prod-local-up  # Run the Go services locally against the cloud services in .env.production
make smoke          # Smoke-test a deployment (prod-local by default)
make test-python    # Intelligence service tests
make train-links    # Retrain the link scorer offline
make links          # Ask for link suggestions over GraphQL
```

Deploying to the free tiers (Render, Vercel, Neon, AuraDB, CloudAMQP, Upstash): see
[docs/deploy.md](docs/deploy.md). CI (`.github/workflows/ci.yml`) runs formatting, vet, race
tests, the frontend build and the end-to-end suite on every PR and on `main`.

## 🏢 Architecture

```
┌─────────────────────────────────────────────────────────────┐
│                     UIGS Architecture                        │
├─────────────────────────────────────────────────────────────┤
│                                                             │
│  ┌─────────────┐    ┌─────────────┐    ┌─────────────┐     │
│  │  Ingestion  │───▶│  RabbitMQ   │───▶│   Graph     │     │
│  │  (Go)       │    │             │    │   Engine    │     │
│  │  :8081      │    │  :5672      │    │  (Go)       │     │
│  └─────────────┘    └─────────────┘    └─────────────┘     │
│         │  outbox          │                  │             │
│         ▼                  ▼                  ▼             │
│  ┌─────────────┐    ┌─────────────┐    ┌─────────────┐     │
│  │  PostgreSQL │    │    Redis    │    │   Neo4j     │     │
│  │  (Audit)    │    │ limits/cache│    │   (Graph)   │     │
│  │  :5432      │    │  :6379      │    │  :7474/7687 │     │
│  └─────────────┘    └─────────────┘    └─────────────┘     │
│                                                             │
└─────────────────────────────────────────────────────────────┘
```

## 📊 Service Endpoints

| Service | Port | UI |
|---------|------|----|
| Ingestion API | 8081 | - |
| Graph Engine | 8082 | - |
| Frontend | 3000 | http://localhost:3000 |
| Neo4j Browser | 7474 | http://localhost:7474 |
| RabbitMQ Mgmt | 15672 | http://localhost:15672 |
| PostgreSQL | 5432 | - |
| Redis | 6379 | - |
| Intelligence API | 8083 | - |

## 📚 Documentation

See the `docs/` folder for comprehensive documentation:

- **[Abstract](docs/abstract.txt)** - Executive summary
- **[Introduction](docs/introduction.txt)** - Problem context and solution
- **[Literature Survey](docs/literature_survey_extended.txt)** - 25 papers analyzed
- **[SRS](docs/srs.txt)** - IEEE 830 requirements
- **[Architecture](docs/architecture_design.txt)** - System design
- **[Phase Plan](docs/project_phase_plan.txt)** - Implementation roadmap
- **[Implementation](docs/implementation_plan.txt)** - Detailed specs
- **[Phase 1 Report](docs/phase1_report.txt)** - Foundation completion
- **[Phase 2 Report](docs/phase2_report.txt)** - Graph Engine completion
- **[Deploy guide](docs/deploy.md)** - Free-tier production setup

## 📄 License

This project is developed for academic purposes.

---

**Phase 1 Acceptance Criteria:**
- [✅] docker-compose up starts all services without errors
- [✅] POST /api/v1/ingest returns 201 with valid JSON payload
- [✅] Payload is visible in PostgreSQL ingestion_events table
- [✅] Message is visible in RabbitMQ queue (via management UI)

**Phase 2 Acceptance Criteria:**
- [✅] Ingested VC results in new nodes in Neo4j
- [✅] Conflicting VCs create CONTRADICTS edges
- [✅] GraphQL query returns correct graph structure
- [✅] Unit tests pass (13 tests)
