"""The scorer: baseline when no model ships, XGBoost with TreeSHAP when one does."""

from __future__ import annotations

from pathlib import Path

import pytest

from app.features import Side
from app.model import LinkModel, ModelError

MODEL = Path(__file__).resolve().parents[1] / "model" / "links-v1.json"


def test_without_a_model_the_baseline_answers(deepak):
    model = LinkModel("")
    assert model.name == "baseline"
    score, contributions = model.score(deepak, deepak)
    assert score > 0.9
    assert contributions


def test_a_missing_model_file_is_an_error():
    with pytest.raises(ModelError):
        LinkModel("/nonexistent/links.json")


@pytest.mark.skipif(not MODEL.exists(), reason="no trained model in the repo")
def test_the_shipped_model_explains_its_scores(deepak):
    model = LinkModel(str(MODEL))
    assert model.name == "xgboost"
    same, contributions = model.score(deepak, deepak)
    assert 0.9 <= same <= 1.0
    # Contributions are shares of the explanation: they add up to one.
    assert abs(sum(abs(c.weight) for c in contributions) - 1.0) < 0.02
    different = Side(attributes={"name": "Someone Else", "email": "other@example.com"})
    assert model.score(deepak, different)[0] < 0.5
