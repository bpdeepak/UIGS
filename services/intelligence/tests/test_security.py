"""The HMAC scheme graph-engine signs with (pkg/auth.ServiceKey)."""

from __future__ import annotations

import pytest

from app import security

SECRET = "test_only_internal_secret_0123456789abcdef"


def signed(body: bytes = b'{"a":1}', path: str = "/v1/links/score", now: float = 1_000_000.0) -> security.SignedRequest:
    timestamp, signature = security.sign(SECRET, "POST", path, body, now=now)
    return security.SignedRequest("POST", path, body, timestamp, signature)


def test_a_signed_request_verifies():
    security.verify(SECRET, signed(), now=1_000_000.0)


def test_another_secret_is_refused():
    with pytest.raises(security.SignatureError):
        security.verify("another_secret_that_is_long_enough_1234", signed(), now=1_000_000.0)


def test_a_tampered_body_is_refused():
    request = signed()
    tampered = security.SignedRequest(request.method, request.path, b'{"a":2}', request.timestamp, request.signature)
    with pytest.raises(security.SignatureError):
        security.verify(SECRET, tampered, now=1_000_000.0)


def test_a_different_path_is_refused():
    request = signed()
    moved = security.SignedRequest(request.method, "/v1/assistant/ask", request.body, request.timestamp, request.signature)
    with pytest.raises(security.SignatureError):
        security.verify(SECRET, moved, now=1_000_000.0)


def test_a_stale_timestamp_is_refused():
    with pytest.raises(security.SignatureError):
        security.verify(SECRET, signed(), now=1_000_000.0 + security.MAX_SKEW_SECONDS + 1)


def test_a_malformed_signature_is_refused():
    request = security.SignedRequest("POST", "/v1/links/score", b"", "1000000", "not-hex")
    with pytest.raises(security.SignatureError):
        security.verify(SECRET, request, now=1_000_000.0)
