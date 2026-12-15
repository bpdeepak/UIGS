"""Verifies the signature graph-engine puts on every call.

The scheme is the Go side's (pkg/auth.ServiceKey), byte for byte, so a request
signed there verifies here:

    signature = hex(HMAC-SHA256(secret, timestamp + "\n" + method + "\n" + path + "\n" + hex(SHA-256(body))))

carried in X-UIGS-Timestamp and X-UIGS-Signature. A timestamp outside the window
is rejected, which bounds how long a captured request stays usable.
"""

from __future__ import annotations

import hashlib
import hmac
import time
from dataclasses import dataclass

TIMESTAMP_HEADER = "X-UIGS-Timestamp"
SIGNATURE_HEADER = "X-UIGS-Signature"

# MAX_SKEW matches the Go side's five minutes.
MAX_SKEW_SECONDS = 300


class SignatureError(Exception):
    """The request is not signed with the shared secret, or is too old to trust."""


@dataclass(frozen=True)
class SignedRequest:
    method: str
    path: str
    body: bytes
    timestamp: str
    signature: str


def sign(secret: str, method: str, path: str, body: bytes, now: float | None = None) -> tuple[str, str]:
    """Return the timestamp and signature headers for a request. Used by tests and tools."""
    timestamp = str(int(now if now is not None else time.time()))
    return timestamp, _mac(secret, timestamp, method, path, body)


def verify(secret: str, request: SignedRequest, now: float | None = None) -> None:
    """Raise SignatureError unless the request carries a fresh, correct signature."""
    try:
        sent_at = int(request.timestamp)
    except (TypeError, ValueError) as err:
        raise SignatureError("missing or malformed timestamp") from err
    current = now if now is not None else time.time()
    if abs(current - sent_at) > MAX_SKEW_SECONDS:
        raise SignatureError("timestamp outside the allowed window")
    try:
        got = bytes.fromhex(request.signature)
    except (TypeError, ValueError) as err:
        raise SignatureError("malformed signature") from err
    want = bytes.fromhex(_mac(secret, request.timestamp, request.method, request.path, request.body))
    # compare_digest keeps the comparison time independent of how much matches.
    if not hmac.compare_digest(got, want):
        raise SignatureError("signature does not match")


def _mac(secret: str, timestamp: str, method: str, path: str, body: bytes) -> str:
    body_hash = hashlib.sha256(body).hexdigest()
    message = "\n".join([timestamp, method.upper(), path, body_hash]).encode()
    return hmac.new(secret.encode(), message, hashlib.sha256).hexdigest()
