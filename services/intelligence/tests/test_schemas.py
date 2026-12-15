"""What one request may carry: the service refuses rather than buffers."""

from __future__ import annotations

import pytest
from pydantic import ValidationError

from app.schemas import MAX_ATTRIBUTES, MAX_VALUE_CHARS, Pair, Side


def test_a_normal_side_is_accepted():
    side = Side(attributes={"email": "a@example.com"}, issuer="did:web:x", issuance_date="2024-01-01")
    assert side.attributes["email"] == "a@example.com"


def test_too_many_attributes_are_refused():
    with pytest.raises(ValidationError):
        Side(attributes={f"a{i}": "v" for i in range(MAX_ATTRIBUTES + 1)})


def test_an_oversized_value_is_refused():
    with pytest.raises(ValidationError):
        Side(attributes={"email": "x" * (MAX_VALUE_CHARS + 1)})


def test_a_pair_needs_two_sides():
    with pytest.raises(ValidationError):
        Pair.model_validate({"pair_id": "p1", "left": {"attributes": {}}})
