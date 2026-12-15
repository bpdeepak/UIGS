"""The HTTP surface: signature required, health open, assistant states."""

from __future__ import annotations

import json

import pytest
from fastapi.testclient import TestClient

from app import security
from app.api import create_app
from app.assistant import Assistant, ProviderError


class ScriptedProvider:
    """A provider that answers from a fixed script, so tests never call a model."""

    name = "scripted"

    def __init__(self, replies: list[str]) -> None:
        self.replies = replies
        self.calls: list[list[dict[str, str]]] = []

    async def complete(self, system: str, messages: list[dict[str, str]]) -> str:
        self.calls.append(messages)
        return self.replies[min(len(self.calls) - 1, len(self.replies) - 1)]


class BrokenProvider:
    name = "broken"

    async def complete(self, system: str, messages: list[dict[str, str]]) -> str:
        raise ProviderError("groq rate limited", "quota")


@pytest.fixture
def client(settings) -> TestClient:
    return TestClient(create_app(settings=settings))


def post(client: TestClient, path: str, payload: dict, secret: str | None = None):
    body = json.dumps(payload).encode()
    headers = {}
    if secret is not None:
        timestamp, signature = security.sign(secret, "POST", path, body)
        headers = {security.TIMESTAMP_HEADER: timestamp, security.SIGNATURE_HEADER: signature}
    return client.post(path, content=body, headers=headers)


# Two agreeing facts, so the pair is corroborated and really is suggested: an email
# on its own scores 1.0 and is held back.
SCORE_BODY = {
    "pairs": [
        {
            "pair_id": "p1",
            "left": {"attributes": {"email": "a@example.com", "name": "Asha Menon"}, "issuer": "did:web:a", "issuance_date": "2024-01-01"},
            "right": {"attributes": {"email": "a@example.com", "name": "Asha Menon"}, "issuer": "did:web:b", "issuance_date": "2024-02-01"},
        }
    ]
}


def test_health_is_open(client):
    body = client.get("/health").json()
    assert body["status"] == "healthy"
    assert body["model"] == "baseline"
    assert body["assistant"] == "disabled"


def test_scoring_requires_a_signature(client, settings):
    assert post(client, "/v1/links/score", SCORE_BODY).status_code == 401
    assert post(client, "/v1/links/score", SCORE_BODY, secret="wrong_secret_but_long_enough_123456").status_code == 401
    assert post(client, "/v1/links/score", SCORE_BODY, secret=settings.hmac_secret).status_code == 200


def test_scoring_returns_a_score_and_an_explanation(client, settings):
    response = post(client, "/v1/links/score", SCORE_BODY, secret=settings.hmac_secret)
    body = response.json()
    assert body["model"] == "baseline"
    assert body["scores"][0]["pair_id"] == "p1"
    assert body["scores"][0]["above_threshold"] is True
    assert body["scores"][0]["contributions"][0]["feature"] == "email_match"


def test_the_assistant_is_off_without_a_provider(client, settings):
    response = post(client, "/v1/assistant/ask", {"question": "hi", "context": {}}, secret=settings.hmac_secret)
    assert response.status_code == 503


def test_the_assistant_answers_and_proposes(settings):
    provider = ScriptedProvider(
        [
            json.dumps(
                {
                    "answer": "<NAME_1> appears in two credentials.",
                    "proposals": [
                        {"kind": "resolve_conflict", "conflict_id": "c1", "preferred_claim_id": "claim-a", "note": "newer"}
                    ],
                }
            )
        ]
    )
    app = create_app(settings=settings, assistant=Assistant(providers=[provider]))
    client = TestClient(app)
    body = {
        "question": "Which name should I keep?",
        "context": {
            "attributes": {"name": "B P Deepak"},
            "conflicts": [
                {
                    "conflict_id": "c1",
                    "attribute": "name",
                    "claim_a_id": "claim-a",
                    "claim_a_value": "B P Deepak",
                    "claim_b_id": "claim-b",
                    "claim_b_value": "B Deepak",
                }
            ],
        },
    }
    response = post(client, "/v1/assistant/ask", body, secret=settings.hmac_secret)
    assert response.status_code == 200
    got = response.json()
    assert got["provider"] == "scripted"
    # The placeholder is put back before the answer leaves the service.
    assert got["answer"] == "B P Deepak appears in two credentials."
    assert got["proposals"][0]["conflict_id"] == "c1"


def test_a_rate_limited_model_reads_as_busy(settings):
    app = create_app(settings=settings, assistant=Assistant(providers=[BrokenProvider()]))
    client = TestClient(app)
    response = post(client, "/v1/assistant/ask", {"question": "hi", "context": {}}, secret=settings.hmac_secret)
    assert response.status_code == 429
    assert response.json()["detail"] == "assistant_busy"

def test_a_refused_model_is_not_reported_as_busy(settings):
    """A wrong key or a retired model name must not look like a temporary rate limit."""

    class RefusedProvider:
        name = "groq"

        async def complete(self, system, messages):
            raise ProviderError("groq refused model retired-model (404): model_not_found", "rejected")

    app = create_app(settings=settings, assistant=Assistant(providers=[RefusedProvider()]))
    client = TestClient(app)
    response = post(client, "/v1/assistant/ask", {"question": "hi", "context": {}}, secret=settings.hmac_secret)
    assert response.status_code == 503
    assert response.json()["detail"] == "assistant_provider_error"


def test_a_malformed_body_with_a_valid_signature_is_a_client_error(client, settings):
    body = b'{"pairs": "not-a-list"}'
    timestamp, signature = security.sign(settings.hmac_secret, "POST", "/v1/links/score", body)
    response = client.post(
        "/v1/links/score",
        content=body,
        headers={security.TIMESTAMP_HEADER: timestamp, security.SIGNATURE_HEADER: signature},
    )
    assert response.status_code == 422


def test_an_oversized_attribute_map_is_refused(client, settings):
    body = {
        "pairs": [
            {
                "pair_id": "p1",
                "left": {"attributes": {f"a{i}": "v" for i in range(500)}},
                "right": {"attributes": {"email": "a@example.com"}},
            }
        ]
    }
    assert post(client, "/v1/links/score", body, secret=settings.hmac_secret).status_code == 422


def test_a_threshold_of_zero_is_honoured(client, settings):
    body = dict(SCORE_BODY, threshold=0.0)
    response = post(client, "/v1/links/score", body, secret=settings.hmac_secret)
    assert response.status_code == 200
    assert response.json()["threshold"] == 0.0


def test_a_body_over_the_cap_is_refused_before_it_is_read(client, settings):
    # The cap has to hold for a caller that has not proved who it is: otherwise one
    # request can make a 512 MB instance buffer whatever it is sent.
    oversized = json.dumps({"pairs": [{"pair_id": "p" * (70 << 10)}]}).encode()
    response = client.post(
        "/v1/links/score",
        content=oversized,
        headers={"content-type": "application/json", "content-length": str(len(oversized))},
    )
    assert response.status_code == 413
    assert response.json()["detail"] == "payload_too_large"


def test_a_body_just_under_the_cap_still_reaches_the_signature_check(client, settings):
    payload = {"pairs": [{"pair_id": "p" * 1000, **SCORE_BODY["pairs"][0]}]}
    assert post(client, "/v1/links/score", payload, secret=settings.hmac_secret).status_code == 200
    assert post(client, "/v1/links/score", payload).status_code == 401


def test_a_high_score_on_one_signal_is_held_back(client, settings):
    # The same email and nothing else: the baseline divides by the weight the two
    # documents share, so this scores 1.0. One fact is not corroboration, so the
    # pair must not be suggested.
    body = {
        "pairs": [
            {
                "pair_id": "email-only",
                "left": {"attributes": {"email": "a@example.com"}, "issuer": "did:web:a", "issuance_date": "2024-01-01"},
                "right": {"attributes": {"email": "a@example.com"}, "issuer": "did:web:b", "issuance_date": "2024-02-01"},
            },
            {
                "pair_id": "name-and-email",
                "left": {"attributes": {"email": "b@example.com", "name": "Asha Menon"}, "issuer": "did:web:a", "issuance_date": "2024-01-01"},
                "right": {"attributes": {"email": "b@example.com", "name": "Asha Menon"}, "issuer": "did:web:b", "issuance_date": "2024-02-01"},
            },
        ]
    }
    response = post(client, "/v1/links/score", body, secret=settings.hmac_secret)
    assert response.status_code == 200
    scores = {score["pair_id"]: score for score in response.json()["scores"]}
    assert scores["email-only"]["score"] == 1.0
    assert scores["email-only"]["above_threshold"] is False
    assert scores["name-and-email"]["above_threshold"] is True
