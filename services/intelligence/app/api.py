"""HTTP API for the intelligence service.

Only graph-engine calls this, and only with an HMAC-signed request; /health is
open so Render can check the container. Start it with
`uvicorn app.api:create_app --factory`.
"""

from __future__ import annotations

import logging
from datetime import datetime, timezone

from fastapi import Depends, FastAPI, HTTPException, Request
from fastapi.responses import JSONResponse
from pydantic import ValidationError
from starlette.concurrency import run_in_threadpool

from app import security
from app.assistant import (
    ASSISTANT_PROMPT_VERSION,
    KIND_EMPTY,
    KIND_QUOTA,
    Assistant,
    ProviderError,
    build_providers,
)
from app.config import Settings, load_settings
from app.links import LinkService
from app.model import LinkModel
from app.schemas import AskRequest, AskResponse, ScoreRequest, ScoreResponse

logger = logging.getLogger(__name__)

# BUSY_ANSWER is what the dashboard shows when the model is rate limited; it is
# a normal state on a free tier, not an error.
BUSY_ANSWER = "The assistant is busy right now. Try again in a minute."

# PROVIDER_ANSWER is the other failure: the provider refused the request, which
# means a wrong key, a retired model name or a malformed call. Retrying will not
# fix it, so it must not come back as "busy".
PROVIDER_ANSWER = "The assistant's model refused the request. Check the provider key and model name."

# UNPARSEABLE_ANSWER is the third failure: the provider answered, but nothing in the
# reply could be read as an answer. Retrying the same question often works, so it is
# reported separately from a refused key and from a spent budget.
UNPARSEABLE_ANSWER = "The assistant could not produce a usable answer."

# MAX_BODY_BYTES matches pkg/auth's maxServiceBody. The body is refused before it is
# read, so an unauthenticated caller cannot make a 512 MB instance buffer for them.
MAX_BODY_BYTES = 64 << 10


def create_app(
    settings: Settings | None = None,
    model: LinkModel | None = None,
    assistant: Assistant | None = None,
) -> FastAPI:
    """Build the app. Tests pass their own settings, model and providers."""
    resolved = settings or load_settings()
    link_model = model or LinkModel(resolved.model_path)
    app = FastAPI(title="UIGS Intelligence", version="1.0.0", docs_url=None, redoc_url=None)
    app.state.settings = resolved
    app.state.links = LinkService(link_model, resolved.link_threshold, resolved.max_pairs)
    app.state.assistant = assistant or Assistant(providers=build_providers(resolved))

    async def signed_body(request: Request) -> bytes:
        """Verify the service signature over the exact bytes that were sent."""
        declared = request.headers.get("content-length", "")
        if declared.isdigit() and int(declared) > MAX_BODY_BYTES:
            raise HTTPException(status_code=413, detail="payload_too_large")
        body = await request.body()
        if len(body) > MAX_BODY_BYTES:
            raise HTTPException(status_code=413, detail="payload_too_large")
        headers = security.SignedRequest(
            method=request.method,
            path=request.url.path,
            body=body,
            timestamp=request.headers.get(security.TIMESTAMP_HEADER, ""),
            signature=request.headers.get(security.SIGNATURE_HEADER, ""),
        )
        try:
            security.verify(request.app.state.settings.hmac_secret, headers)
        except security.SignatureError as err:
            # Say nothing about which part failed: that is a hint for an attacker.
            logger.info("rejected unsigned request", extra={"path": request.url.path, "reason": str(err)})
            raise HTTPException(status_code=401, detail="unauthorized") from err
        return body

    @app.get("/health")
    async def health() -> dict:
        return {
            "status": "healthy",
            "service": "intelligence",
            "version": "1.0.0",
            "model": app.state.links.model_name,
            "assistant": app.state.assistant.provider_name if app.state.assistant.enabled else "disabled",
            # graph-engine reads these to key its answer cache: an answer from the old
            # model or the old prompt must not be served after either changes.
            "assistant_model": app.state.assistant.provider_model,
            "assistant_prompt_version": ASSISTANT_PROMPT_VERSION,
            "timestamp": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        }

    @app.post("/v1/links/score", response_model=ScoreResponse, openapi_extra=_body_schema(ScoreRequest))
    async def score_links(body: bytes = Depends(signed_body)) -> ScoreResponse:
        request = parse(ScoreRequest, body)
        service: LinkService = app.state.links
        # threshold 0.0 is a real request, so test for None rather than truthiness.
        threshold = service.threshold if request.threshold is None else request.threshold
        # Scoring is CPU work: keep it off the event loop that serves other requests.
        scores = await run_in_threadpool(service.score, request.pairs, threshold)
        return ScoreResponse(model=service.model_name, threshold=threshold, scores=scores)

    @app.post("/v1/assistant/ask", response_model=AskResponse, openapi_extra=_body_schema(AskRequest))
    async def ask(body: bytes = Depends(signed_body)) -> AskResponse | JSONResponse:
        if not app.state.assistant.enabled:
            raise HTTPException(status_code=503, detail="assistant_disabled")
        request = parse(AskRequest, body)
        try:
            return await app.state.assistant.ask(request.question, request.context, request.reveal_private)
        except ProviderError as err:
            logger.warning("assistant unavailable (%s): %s", err.kind, err)
            if err.kind == KIND_QUOTA:
                # 429 with a retry hint is a state the dashboard knows how to show.
                return JSONResponse(status_code=429, content={"detail": "assistant_busy", "message": BUSY_ANSWER})
            if err.kind == KIND_EMPTY:
                return JSONResponse(
                    status_code=503, content={"detail": "assistant_unparseable", "message": UNPARSEABLE_ANSWER}
                )
            return JSONResponse(
                status_code=503, content={"detail": "assistant_provider_error", "message": PROVIDER_ANSWER}
            )

    return app


def _body_schema(model: type) -> dict:
    """Document the request body that the handler parses itself.

    The handler has to read the raw bytes to check the signature, so FastAPI cannot
    infer the body from a parameter; the schema is attached explicitly instead, which
    keeps the committed contract complete.
    """
    return {
        "requestBody": {
            "required": True,
            "content": {"application/json": {"schema": model.model_json_schema(ref_template="#/components/schemas/{model}")}},
        }
    }


def parse(model: type, body: bytes):
    """Parse a signed body, turning a contract violation into a 422 rather than a 500."""
    try:
        return model.model_validate_json(body)
    except ValidationError as err:
        # The detail names fields and bounds; it never echoes the caller's values.
        raise HTTPException(status_code=422, detail=err.errors(include_input=False, include_url=False)) from err
