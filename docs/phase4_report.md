# Phase 4 - Intelligence: what was built

Branch `feat/phase-4-intelligence`, cut from `main`. Nothing was pushed to `main`
and no pull request was opened.

> **Status, 26 Dec 2026.** That paragraph described the branch on the day it was
> written, not the repository now. The work landed on `main` in pieces over the
> following week, and four of the six open items below are closed:
>
> - **Item 2, the dashboard panel, is built.** `SuggestionsView` and
>   `AssistantPanel` call `linkSuggestions`, `confirmLink`, `rejectLink` and
>   `askAssistant`, with the score bars reading `contributions[].weight`.
> - **Item 3, end-to-end coverage of the suggestion flow, is written** (PR #13).
>   It caught a real defect on the way: writing the `LIKELY_SAME` edges never
>   dropped the cached graph, so the panel could offer a pair the graph view did
>   not show.
> - **Item 4, what a sparse graph shows, is decided** (PR #14). The panel says
>   "Nothing to review right now" and explains what makes a pair appear, because
>   an empty list has three causes it cannot tell apart.
> - **Item 6, the label exporter, exists** (PR #11): `training/export_labels.py`
>   turns `link_decisions` into labelled pairs. `training/train.py` still does not
>   read its output, which is the remaining half of that item.
>
> Items 1 (a model key), 5 (the first deploy) and T4.9 (VC `proof` verification,
> deferred on purpose) stand as written.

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

## Independent review: what was fixed, and what was not

A second agent reviewed the branch with none of this context. Its findings, and what
happened to each:

| Finding | What was done |
|---|---|
| A decided pair came back after a rebuild and could never be answered again | The reset carries the answers: the demo reset lists the user's recorded decisions and puts them in the RESET payload, and the graph engine replays them once the credentials are in. A decision whose credentials are gone is skipped, not fatal. Tests: the payload carries both answers; a reset whose answers cannot be read is refused rather than recorded; the processor replays them |
| The assistant's proposal could never be applied: the conflict context had no claim ids | `AskConflict` and `ConflictView` carry `claim_a_id`/`claim_b_id`; the Python prompt shows `claim_id=value`; a proposal whose claim id is not one of the conflict's claims is dropped on both sides. Go test: a made-up claim id is dropped |
| The unauthenticated body was buffered before the signature check | `MAX_BODY_BYTES = 64 KiB`: refused from `content-length` before reading, and again after reading. Test: an oversized unsigned body is a 413, and a body just under the cap still reaches the signature check |
| Reversed pair order made two edges, and `CheckLink` matched one direction | The pair is sorted before the edge id is derived, and both directions are matched |
| A request that omitted `confirmed` was recorded as a permanent rejection | The field is `*bool`; a missing value is a 400. Tests cover both |
| Every scorer failure looked like "no suggestions", a wrong secret included | A 4xx from the scorer is `ErrRejected`: logged at Error and returned. Timeouts and 5xx keep serving the previous list |
| The Dockerfile hardcoded port 8083 | `CMD` binds `${PORT:-8083}`, and the healthcheck reads the same variable |
| The request bodies were undocumented in the committed OpenAPI, and the live Go-to-Python check only ran by hand | Real request models (`ScoreRequest`, `AskRequest`) in the contract while the raw body stays what is signed, and a CI step that starts `intelligence` and runs `TestLive` |
| httpx failures were not provider errors; a failed answer charged quota | `httpx.TimeoutException`/`TransportError` become `ProviderError`, and the question is charged after the model answered |
| The fallback provider could inherit a partial conversation | Each provider gets its own copy of the message list |
| `changed` was always true on a replay | `ApplyLinkDecision` reports whether the edge is new |
| `pyyaml` in runtime requirements; `uvicorn[standard]` for a single worker | Moved to dev requirements; plain `uvicorn` |
| The question reached the model raw and attribute names went unescaped into the prompt | The question is pseudonymised like every other value, and prompt structure characters are stripped from names and ids |
| The eval fixture held his real name, email and date of birth | Replaced with a synthetic identity. The dead `proposals_must_reference_context` key is gone: `run.py` enforces it on every case |

Not changed, with the reason: the review suggested making the audit log the source of
truth for the decided set. It already is for the answers themselves, and the reset now
carries them; reading `link_decisions` from graph-engine would mean giving that service
a Postgres connection it does not have, which breaks the rule that each service keeps
its own store. If the decided set ever needs to be readable without a reset, an
internal endpoint on ingestion is the smaller step.

## What the scorer does at a realistic base rate

The training comparison in `training/train.py` scores an even split of matching and
non-matching pairs. That measures whether the model can tell two documents apart; it
does not measure the suggestion panel, where a real candidate set holds one or two
matches among twenty documents.

`training/evaluate.py` builds candidate sets at a 5% base rate (`--sets 300`, twenty
candidates each, one true match), on three document shapes, and scores them with the
model that ships. Full output, curves included, in `training/prevalence.json`.

| Shape | Prevalence | Model | Average precision | Precision @ 0.6 | Recall @ 0.6 | Sets with the match on top | Wrong suggestions per screen |
|---|---|---|---|---|---|---|---|
| sparse | 5% | xgboost | 0.432 | 0.563 | 0.357 | 42.7% | 0.28 |
| sparse | 5% | baseline | 0.233 | 0.531 | 0.343 | 30.3% | 0.30 |
| dense | 5% | xgboost | 0.996 | 0.974 | 0.990 | 99.3% | 0.03 |
| dense | 5% | baseline | 0.994 | 1.000 | 0.983 | 99.3% | 0.00 |
| noisy | 5% | xgboost | 0.986 | 0.977 | 0.977 | 98.7% | 0.02 |
| noisy | 5% | baseline | 0.976 | 0.993 | 0.937 | 98.0% | 0.01 |

On the same shapes at an even split, average precision is 0.763 (sparse), 1.000
(dense) and 0.997 (noisy) for the model. The balanced number overstates the model on
thin documents by a wide margin, and that is where the honest statement is:

**When a graph's documents are thin, the shipped threshold is not good enough.** At a
5% base rate on the sparse shape, a suggestion that fires is right about half the time
(precision 0.563), and only 42.7% of screens put the true match on top. The balanced
figures hide this completely. The curve says where the trade sits, without tuning
anything: on the sparse shape at 0.3 the model fires on 55.7% of true matches at
precision 0.324; at 0.8 it is precision 0.918 on 18.7% recall; at 0.9 it is precision
1.000 on 17.3% recall. The shipped 0.6 is a middle point that is defensible for dense
graphs and too eager for sparse ones. A per-shape threshold, or requiring a second
corroborating signal before a thin pair is suggested, is the fix, and it is a product
decision rather than a measurement.

On dense and noisy documents the model holds up at the realistic rate: precision stays
above 0.97 at the shipped threshold, with roughly one wrong suggestion every 30 to 50
screens. It beats the baseline on average precision on every shape, but on complete
documents the two are close, so the model earns its place without earning much.

## The corroboration rule: two independent signals

The prevalence numbers above left one decision open: the threshold is too eager when a
pair's evidence is thin. His call was to require corroboration rather than move the
number, so the rule is now a rule:

**A pair is suggested only when at least two different signal families agree and the
score clears the threshold. A pair that fails is held back entirely, not shown with a
low score.**

A family is one fact the two documents agree on, and one family counts once however
many attributes it covers, because the same fact written twice is not corroboration:

| Family | Agrees when | Why it is one family |
|---|---|---|
| name | name similarity >= 0.85 (near-identical spelling) | a full name, a `givenName`/`familyName` pair and an initial-and-surname variant are all the same fact |
| contact | an email match or a phone match | both are how to reach someone; a document carrying both is one record of that, which is exactly the case where one wrong link would count twice |
| birth | the date of birth matches | |
| address | address token overlap >= 0.6 | |

Deliberately not signals: `shared_issuer` and `issued_together` say where a document
came from, not who it is about, and `attribute_overlap` is a summary of the other
features, so counting it would count the same fact again. The rule lives in
`app/corroboration.py`, and graph-engine now honours the scorer's `above_threshold`
flag instead of re-applying the threshold, so a held-back pair cannot come back on the
panel.

### Before and after, sparse documents at a 5% base rate

300 screens of 20 candidates, one true match each, scored by the model that ships:

| | Score only | Score + corroboration |
|---|---|---|
| Precision at 0.6 | 0.563 | 1.000 |
| Recall at 0.6 | 0.357 | 0.040 |
| Screens with the match on top | 42.7% | 18.0% |
| Suggestions shown (of 300 true matches) | 190 | 12 |
| Wrong suggestions | 83 | 0 |
| Screens left empty | 50.3% | 96.0% |
| Screens with only a wrong suggestion | 14.0% | 0.0% |

The rule does what it was asked to do: every wrong suggestion is gone. It also removes
almost every right one, because a thin graph rarely carries two independent facts about
the same person in common. Recall falls by 31.7 points, and 178 of the 190 suggestions
disappear. The 18.0% "match on top" figure is not a ranking result: on a screen where
everything was held back the top candidate is arbitrary.

On the other two shapes the rule costs much less:

| Shape | Precision before to after | Recall before to after | Screens empty before to after |
|---|---|---|---|
| dense | 0.974 to 0.993 | 0.990 to 0.917 | 0.7% to 8.3% |
| noisy | 0.977 to 1.000 | 0.977 to 0.847 | 1.0% to 15.3% |

So: on a graph whose documents carry most of a person's facts, the rule trades 7 points
of recall for no wrong suggestions. On a graph of thin documents it leaves the panel
nearly empty, which is the honest outcome of refusing to guess, but he should know that
a sparse graph will show almost nothing. Whether a sparse graph should say "not enough
evidence yet" rather than nothing at all is a product question and is not decided here.

## Open items

1. **A model key for the assistant.** Set `GROQ_API_KEY` (or `GEMINI_API_KEY`) on the
   intelligence service. Without one, `askAssistant` answers `ASSISTANT_DISABLED`
   and link scoring works normally. Nothing else is blocked on it.
2. **A dashboard panel.** The API is complete and tested (`linkSuggestions`,
   `confirmLink`, `rejectLink`, `askAssistant`), but no screen calls it yet: Phase 4's
   task table has no frontend task, so it was left out of this branch rather than
   half-built. The score bars read `contributions[].weight`.
3. **End-to-end coverage in Compose.** CI now starts `intelligence` and runs the live
   Go-to-Python check against it, so a wire-format or signature mismatch fails the
   build. The e2e suite still does not exercise the suggestion flow itself: two sample
   credentials that share a name and email, `make links` returns a suggestion,
   `confirmLink` writes `CONFIRMED_SAME`, and a replay rebuilds it is the next test
   worth writing.
4. **What a sparse graph shows.** The corroboration rule removes every wrong suggestion
   on thin documents and 96% of the screens end up empty. Whether that should read as
   "nothing to suggest" or "not enough evidence yet, add another credential" is a
   product decision; the numbers are in `training/prevalence.json`.
5. **Deploy.** `render.yaml` has the third service and the `INTELLIGENCE_URL` wiring;
   the first deploy needs his Render account, and the Blueprint will ask for
   `INTELLIGENCE_URL` (graph-engine) and the model keys.
6. **Retraining on real labels.** `link_decisions` is the label store. A small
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
Pull request #6 is open against `main` and not merged; the review fixes and this
measurement are further commits on the same branch.
