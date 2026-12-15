# Intelligence service (Python)

Phase 4 of UIGS: the link scorer and the identity assistant. graph-engine calls it
over HTTPS with HMAC-signed requests, and it holds **no database credentials and no
user state** — the graph slice it needs arrives with each request. That is what lets
it fit a 512 MB free Render instance.

```
graph-engine ──signed POST /v1/links/score──▶ intelligence ──▶ XGBoost + TreeSHAP
             ──signed POST /v1/assistant/ask─▶              ──▶ Groq (Gemini fallback)
```

## Endpoints

| Endpoint | Auth | What it does |
|---|---|---|
| `GET /health` | none | Liveness; says which scorer is loaded and whether the assistant is on |
| `POST /v1/links/score` | HMAC | Scores pairs of credentials, with per-feature contributions |
| `POST /v1/assistant/ask` | HMAC | Answers a question about the graph slice sent with it |

The contract is `api/openapi/intelligence.v1.yaml`, generated from the app by
`scripts/export_openapi.py` and checked in CI so a change to it shows up in review.

Requests are signed exactly as `pkg/auth.ServiceKey` signs them:

```
signature = hex(HMAC-SHA256(secret, timestamp + "\n" + method + "\n" + path + "\n" + hex(SHA-256(body))))
```

carried in `X-UIGS-Timestamp` and `X-UIGS-Signature`, with a five minute window.

## The scorer

- **Baseline:** the weighted-Jaccard score from the v1 design (email 0.9, phone 0.8,
  address 0.5, dob 0.4, name 0.3). It needs no model file, so the service always
  answers, and it is the benchmark the model has to beat.
- **Model:** XGBoost on eight pair features (exact matches, Jaro-Winkler on names,
  address token overlap, date distance, shared issuer, issue-date proximity, overall
  attribute overlap). Explanations are TreeSHAP values from `pred_contribs`, so the
  `shap` package is not needed at runtime.
- **Training is offline:** `python -m training.train` builds a synthetic population,
  writes `model/links-v1.json` and `training/metrics.json`. Nothing trains in
  production.

Last run (`training/metrics.json`, 6000 train / 2000 test pairs, disjoint people):

| Scorer | AUC | precision@10 | precision@0.6 | recall@0.6 |
|---|---|---|---|---|
| baseline | 0.8693 | 1.0000 | 0.9789 | 0.6970 |
| xgboost | 0.9184 | 1.0000 | 0.9606 | 0.7310 |

Retraining on real labels is the next step: `link_decisions` in Postgres holds every
confirm/reject the user has made.

## The assistant

- **Providers:** Groq first, Gemini as the fallback, both free tiers, both plain HTTPS.
  `LLMProvider` is a two-method interface, so adding one is a small change.
- **Tools:** three read-only searches over the context that came with the question.
  The model never writes a query and never sees a database.
- **Human in the loop:** anything that would change the graph comes back as a
  proposal. Only the dashboard's mutation applies it.
- **Privacy:** values are replaced with `<EMAIL_1>`-style placeholders before they
  reach a model, and put back afterwards. The mapping never leaves the process.
- **Budget and cache live in graph-engine**, which already holds the Redis connection:
  a per-user daily quota and answers keyed by a fingerprint of the graph, so a
  changed graph never serves an old answer.

`evals/run.py` is the regression set, run weekly by
`.github/workflows/llm-evals.yml`.

## Running it

```bash
# Locally, against the Compose stack
docker compose up -d intelligence

# Or straight from the directory
python -m pip install -r requirements-dev.txt
APP_ENV=development INTERNAL_HMAC_SECRET=dev_only_internal_secret_change_me_0123456789 \
  LINK_MODEL_PATH=model/links-v1.json \
  uvicorn app.api:create_app --factory --port 8083

python -m pytest -q          # 44 tests
python -m training.train     # retrain and re-measure
python evals/run.py          # needs GROQ_API_KEY
```

## Settings

| Variable | Default | Meaning |
|---|---|---|
| `APP_ENV` | production | Fails closed: anything but `development`/`test` rejects the development secret |
| `INTERNAL_HMAC_SECRET` | dev secret | Must equal the Go services' |
| `LINK_MODEL_PATH` | empty | Empty means the baseline answers |
| `LINK_THRESHOLD` | 0.6 | Score a pair needs to be suggested |
| `LINK_MAX_PAIRS` | 200 | Pairs scored in one request |
| `ASSISTANT_ENABLED` | true | Operator kill switch |
| `GROQ_API_KEY` / `GEMINI_API_KEY` | empty | No key means the assistant reports itself disabled |
| `LLM_TIMEOUT_SECONDS` | 20 | Per provider call |

## Free-tier notes

- Render free web service: 512 MB, sleeps after 15 minutes idle. Measured memory with
  xgboost and fastapi imported: ~104 MB.
- Groq and Gemini free tiers rate limit; the service answers `429 assistant_busy` and
  the dashboard shows "the assistant is busy, try again in a minute".
- graph-engine caches the last suggestion list for 24 hours and serves it when the
  scorer is asleep, so a cold start never shows an error.
