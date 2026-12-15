"""Inputs a well-behaved caller would never send, and the answers must still be sane."""

from __future__ import annotations

import math
from pathlib import Path

import pytest

from app import baseline
from app.features import features
from app.links import LinkService, clamp
from app.model import LinkModel, ModelError
from app.schemas import Pair, Side


def test_a_score_is_always_finite_and_in_range():
    assert clamp(float("nan")) == 0.0
    assert clamp(float("inf")) == 1.0
    assert clamp(float("-inf")) == 0.0
    assert clamp(1.4) == 1.0
    assert clamp(-0.2) == 0.0


def test_extreme_values_do_not_break_the_features():
    huge = "x" * 4096
    sides = [
        Side(attributes={"email": huge}),
        Side(attributes={"name": "🙂" * 500, "dateOfBirth": "not-a-date"}),
        Side(attributes={"phone": "000000000000000000000000"}),
        Side(attributes={}),
    ]
    for left in sides:
        for right in sides:
            got = features(left, right)
            assert all(0.0 <= v <= 1.0 for v in got.values()), got
            score, _ = baseline.score(left, right)
            assert math.isfinite(score)


def test_two_empty_sides_score_zero():
    assert baseline.score(Side(attributes={}), Side(attributes={}))[0] == 0.0


def test_a_corrupt_model_file_is_refused(tmp_path: Path):
    corrupt = tmp_path / "links.json"
    corrupt.write_text("this is not a model")
    with pytest.raises(ModelError):
        LinkModel(str(corrupt))


def test_a_threshold_of_zero_is_a_real_request():
    # 0.0 is falsy; the service must still honour it rather than fall back to 0.6.
    # The pair agrees on a name and an address, so the corroboration rule passes and
    # the threshold is the only thing left deciding.
    service = LinkService(LinkModel(""), threshold=0.6, max_pairs=10)
    left = Side(attributes={"name": "Asha Menon", "address.street": "12 MG Road", "address.city": "Bengaluru"})
    right = Side(attributes={"name": "Asha Menon", "address.street": "12 MG Road"})
    pair = Pair(pair_id="p1", left=left, right=right)
    assert service.score([pair], threshold=0.0)[0].above_threshold is True
    assert service.score([pair], threshold=0.99)[0].above_threshold is False
