# Phase 4 - Intelligence: what was built

Branch `feat/phase-4-intelligence`, cut from `main`. Nothing was pushed to `main`
and no pull request was opened.

Phase 4 adds the third service from `docs/implementation_plan_v2.md` §4.3 and wires
it into the two Go services: a Python scorer that says how likely two credentials
describe the same person, the graph edges and mutations that record the user's
answer, and an assistant that reads the graph without ever writing to it.

## What a user gets

1. The dashboard asks `linkSuggestions`. graph-engine pairs up the caller's
   credentials, sends the pairs to the scorer, and returns the pairs above the
   threshold with the reason for each score.
2. Those pairs are also written to Neo4j as `LIKELY_SAME` edges, so the graph view
   and the panel agree.
3. `confirmLink` / `rejectLink` record the answer twice: as a `LINK` event in the
   Postgres audit log (so a rebuilt graph keeps it, and the scorer can be retrained
   on it) and as a `CONFIRMED_SAME` / `LINK_REJECTED` edge in Neo4j (so the pair is
   never suggested again).
4. `askAssistant` answers questions about the caller's graph, with any change it
   suggests returned as a proposal the user has to click.

## Task status

| ID | Task | State |
|---|---|---|
| T4.1 | OpenAPI contract + HMAC signing shared by Go and FastAPI | Done: `api/openapi/intelligence.v1.yaml` generated from the app and diffed in CI; `app/security.py` is byte-compatible with `pkg/auth.ServiceKey`, proven by a live cross-language test |
| T4.2 | Synthetic pair dataset + feature extraction | Done: `training/dataset.py` with hard negatives (shared surname and city, homonyms), `app/features.py` with eight features |
| T4.3 | Train XGBoost offline, compare to the baseline, log metrics | Done: `training/train.py` writes `model/links-v1.json` (108 KB) and `training/metrics.json` |
| T4.4 | `/v1/links/score` with TreeSHAP; graph-engine writes `LIKELY_SAME` | Done |
| T4.5 | Confirm/reject feed labels back | Done: `link_decisions` table, `LINK` audit events, `GET`-able for the offline trainer through the same table |
| T4.6 | `LLMProvider` (Groq, Gemini fallback) + assistant with read-only tools and HITL | Done, with one deviation: the agent loop is hand-written, not LangGraph (see Decisions) |
| T4.7 | PII pseudonymisation, opt-in, quota and answer cache | Done: placeholders in `app/pseudonymize.py`; quota and cache live in graph-engine, keyed by a fingerprint of the graph |
| T4.8 | LLM regression eval set on a weekly schedule | Done: `evals/questions.json`, `evals/run.py`, `.github/workflows/llm-evals.yml` |
| T4.9 | VC `proof` verification (Ed25519Signature2020) | **Not done**, on purpose (see Open) |
| T4.10 | Deploy intelligence as a third Render service inside 512 MB | Configured: `render.yaml` + Dockerfile; measured ~104 MB resident with xgboost loaded. Not deployed - that needs his Render account |

## Verification

- `go test ./...` in `pkg`, `services/ingestion`, `services/graph-engine`: all green
  (`gofmt`, `go vet` clean too). New packages: `internal/intelclient`,
  `internal/links`, `internal/assistant`, plus tests for `graph.Candidates`,
  `graph.Suggestions`, the link store's decisions, the ingestion handler and the
  GraphQL surface.
- `python -m pytest` in `services/intelligence`: 44 passed.
- Cross-language check, which is the one that catches a signature or field-name
  mistake that unit tests cannot: the real FastAPI app was started locally and
  `intelclient`'s `TestLive` scored through it -
  `model=xgboost same=0.998 different=0.225`.
- Training comparison, 6000 train / 2000 test pairs from disjoint populations:
  baseline AUC 0.8693, XGBoost AUC 0.9184; precision@0.6 0.979 vs 0.961, recall@0.6
  0.697 vs 0.731.

## Decisions, and the readings taken where the plan was ambiguous

1. **"Fragment" has no node type in the Go model.** The v1 architecture draws
   `LIKELY_SAME` between fragments; the Go graph has `Credential` nodes and no
   `Fragment`. Suggestions therefore pair the caller's credentials, and the edges run
   Credential-to-Credential. Inventing `Fragment` nodes would have duplicated every
   credential.
2. **The weighted-Jaccard denominator.** The v1 formula divides by the sum of the
   weights but does not say over which attributes. It is divided by the weight of the
   families both credentials carry, otherwise a pair sharing only an email could
   never reach 0.6 however well that email matches.
3. **A rejection needs somewhere to live.** `LIKELY_SAME` is "suggested", so a
   rejected pair gets `LINK_REJECTED`. It is an addition to the edge vocabulary in
   the plan, and it is what stops the same suggestion coming back.
4. **Quota and cache are in graph-engine, not the Python service.** The plan puts
   them in Redis, but only graph-engine holds a Redis connection, and keeping the
   Python service stateless is what keeps it inside 512 MB with no database
   credentials. The answer cache key includes a hash of the question *and* the graph
   slice, so a changed graph is a cache miss rather than a stale answer.
5. **The assistant is not LangGraph.** The loop is one provider call, at most three
   tool steps and a strict-JSON reply: about 120 lines with no dependency. LangGraph
   would have added tens of megabytes and a second model abstraction to a 512 MB
   free instance for a single-agent, three-tool loop. If you want the LangGraph
   bullet, `LLMProvider` and `Assistant._run` are the only two things that change.
6. **A sleeping scorer must not look broken.** On any scorer error graph-engine
   serves the last cached list (kept 24 hours) and logs a warning; with no cache it
   returns an empty list, never an error. Free-tier services sleep after 15 minutes,
   so this is the normal case, not an edge case.
7. **Ed25519 proof verification (T4.9) was left out.** Verifying
   `Ed25519Signature2020` needs JSON-LD canonicalisation (URDNA2015) and DID
   resolution, neither of which exists in this stack, and a trusted-issuer registry
   to be meaningful. Faking it with an invented proof type would have been worse than
   leaving it: today `proof` is stored and ignored, and uploads cannot pose as a
   verified sign-in (that guard already exists from Phase 2b).

## Hardening and resource pass

Everything below was added on the same branch after the first review request.

### What the pass found and fixed

| Finding | Fix |
|---|---|
| A signed body that broke the contract raised an unhandled validation error, so a bad request was a 500 | `app/api.py` parses through one helper that turns a contract violation into a 422 |
| `threshold: 0.0` fell back to the default, because 0 is falsy | Explicit `is None` checks in the route and the link service |
| A non-finite score would serialise to invalid JSON | `clamp`: NaN to 0, infinities to the ends of the range |
| The pairwise loop was unbounded: 5000 credentials meant 12.5 million comparisons | `MaxCandidateCredentials = 64` (at most 2016 pairs per pass) |
| The suggestion list written to Redis and Neo4j had no ceiling | `maxStoredSuggestions = 50` |
| An outbound response was decoded with no size limit | `maxResponseBody = 1 MiB` in the intelligence client, and the success body of a decision is drained so the connection is reused |
| One request could carry an unbounded attribute map, question or prompt | `MAX_ATTRIBUTES 200`, `MAX_VALUE_CHARS 4096`, question 500 characters, prompt context 4000 characters, tool loop 3 steps |
| The assistant charged the daily quota before a question that could not be answered | Question length is checked first |

### Tests added for the failure paths

Go: an oversized response is refused; a cancelled context ends the outbound call instead of waiting out the 30 s client timeout; 5000 credentials stay bounded; 8 concurrent confirm/reject attempts produce exactly one winner and the rest get `ALREADY_DECIDED`; the stored list stays under the cap; a cancelled request reads as an empty list rather than an error; an oversized question never reaches the model. The whole suite now runs under `-race` in all three modules.

Python: a malformed body with a valid signature is a 422; an oversized attribute map is a 422; `threshold: 0.0` is honoured; NaN and infinities clamp; 4 KiB values, unicode names and unparseable dates all keep every feature in [0, 1]; a corrupt model file is refused; a large graph produces a bounded prompt.

### Numbers (measured on the dev box, 2026-12-15)

| Measure | Value |
|---|---|
| `import app.api` | 0.19 s, 44.5 MB resident |
| xgboost model load at startup | 0.24 s, 108.5 MB resident |
| One scored pair, model | 0.43 ms |
| One scored pair, baseline | 0.27 ms |
| Idle CPU after startup | none: no background tasks, no polling |
| Outbound timeouts | intelligence 30 s, ingestion 30 s, Groq/Gemini 20 s; no retries anywhere, so no retry storm |

### Bounds and expiry, in one place

| Thing | Bound |
|---|---|
| Credentials considered per suggestion pass | 64 |
| Pairs sent to the scorer | 200 (`LINK_MAX_PAIRS`) |
| Suggestions cached and written to the graph | 50 |
| Suggestion cache | 10 min fresh, 24 h stale, invalidated on every graph change |
| Assistant answer cache | 6 h, keyed by a fingerprint of question plus graph |
| Assistant quota | 20 questions per user per day (`ASSISTANT_DAILY_QUOTA`), counter expires after 25 h |
| Attributes, values, question, prompt | 200 / 4096 / 500 / 4000 characters |
| Tool loop | 3 steps |
| Response buffered from the intelligence service | 1 MiB |
| Graph cache (pre-existing) | 60 s, versioned per user |

### Dependencies the branch adds

| Dependency | Why |
|---|---|
| fastapi, uvicorn, pydantic | the service itself |
| httpx | the two model providers, plain HTTPS |
| xgboost | the scorer and its TreeSHAP explanations (brings numpy) |

Dropped before pushing: `numpy` (xgboost already requires it, and nothing imports it directly), `pyyaml` (only the OpenAPI export script needs it, so it moved to `requirements-dev.txt`), and the `uvicorn[standard]` extra, which pulls uvloop, httptools, watchfiles and PyYAML that a single-worker free instance does not use.

### Idle behaviour on a sleeping instance

The Python service has no timers, no pollers and no scheduled work: it sleeps when Render sleeps, and the first request after a cold start pays only the process start plus the 0.24 s model load. graph-engine's only background loop is the expiry scheduler that already existed (60 s ticker, in-process, and a ticker does not keep a Render service awake: only inbound traffic does). Nothing new polls a free-tier service on a short interval, and no call retries, so a sleeping or rate-limited dependency costs one failed call, not a storm.

## Open items

1. **A model key for the assistant.** Set `GROQ_API_KEY` (or `GEMINI_API_KEY`) on the
   intelligence service. Without one, `askAssistant` answers `ASSISTANT_DISABLED`
   and link scoring works normally. Nothing else is blocked on it.
2. **A dashboard panel.** The API is complete and tested (`linkSuggestions`,
   `confirmLink`, `rejectLink`, `askAssistant`), but no screen calls it yet: Phase 4's
   task table has no frontend task, so it was left out of this branch rather than
   half-built. The score bars read `contributions[].weight`.
3. **End-to-end coverage in Compose.** `intelligence` is in `docker-compose.yml`, but
   the e2e suite does not start it yet. The next test worth writing is: two sample
   credentials that share a name and email, `make links` returns a suggestion,
   `confirmLink` writes `CONFIRMED_SAME`, and a replay rebuilds it.
4. **Deploy.** `render.yaml` has the third service and the `INTELLIGENCE_URL` wiring;
   the first deploy needs his Render account, and the Blueprint will ask for
   `INTELLIGENCE_URL` (graph-engine) and the model keys.
5. **Retraining on real labels.** `link_decisions` is the label store. A small
   exporter (`SELECT source_id, target_id, confirmed FROM link_decisions`) feeding
   `training/train.py` is the next step once the demo account has a few answers.

## What he needs to do

```bash
git fetch origin
git switch feat/phase-4-intelligence
make test-go          # Go tests
make test-python      # intelligence tests
make up               # brings up intelligence too
make links            # asks for suggestions over GraphQL
```
Then review, and raise the pull request himself.
