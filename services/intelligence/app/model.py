"""The link scorer: a trained XGBoost model when one ships, else the baseline.

The model is loaded once at startup. Its explanations are TreeSHAP values taken
from XGBoost itself (`pred_contribs`), not from the `shap` package, so the
service keeps its memory for the model rather than for a second copy of it.
"""

from __future__ import annotations

import logging
import math

from app import baseline, explain
from app.features import FEATURE_NAMES, Side, features, vector_from
from app.schemas import Contribution

logger = logging.getLogger(__name__)


class ModelError(RuntimeError):
    """The model file cannot be used; the service refuses to guess with it."""


class LinkModel:
    """Scores a pair of credentials and explains the score."""

    def __init__(self, model_path: str = "") -> None:
        self._booster = None
        self._name = "baseline"
        if model_path:
            self._load(model_path)

    @property
    def name(self) -> str:
        return self._name

    def score(self, left: Side, right: Side) -> tuple[float, list[Contribution]]:
        """Return the probability that both credentials describe the same person."""
        score, contributions, _ = self.score_with_features(left, right)
        return score, contributions

    def score_with_features(
        self, left: Side, right: Side
    ) -> tuple[float, list[Contribution], dict[str, float]]:
        """Score a pair and return the features it was scored on.

        The caller applies rules (corroboration) to the same numbers the score came
        from, instead of extracting them a second time and risking a disagreement.
        """
        values = features(left, right)
        if self._booster is None:
            score, shares = baseline.score(left, right, values)
            return score, explain.from_baseline(values, shares), values
        score, shap = self._predict(values)
        return score, explain.from_model(values, shap), values

    def _predict(self, values: dict[str, float]) -> tuple[float, dict[str, float]]:
        # Imported here so the baseline path never pays for loading xgboost.
        import xgboost as xgb

        matrix = xgb.DMatrix([vector_from(values)], feature_names=list(FEATURE_NAMES))
        contribs = self._booster.predict(matrix, pred_contribs=True)[0]
        margin = float(sum(float(c) for c in contribs))
        shap = {name: float(c) for name, c in zip(FEATURE_NAMES, contribs[:-1])}
        return 1.0 / (1.0 + math.exp(-margin)), shap

    def _load(self, path: str) -> None:
        import xgboost as xgb

        booster = xgb.Booster()
        try:
            booster.load_model(path)
        except Exception as err:  # xgboost raises its own types for a bad file
            raise ModelError(f"loading {path}: {err}") from err
        if booster.feature_names is None:
            raise ModelError(f"{path} has no feature names, so its inputs cannot be checked")
        if tuple(booster.feature_names) != FEATURE_NAMES:
            raise ModelError(f"{path} was trained on {booster.feature_names}, this build expects {list(FEATURE_NAMES)}")
        self._booster = booster
        self._name = "xgboost"
        logger.info("link model loaded", extra={"path": path, "trees": booster.num_boosted_rounds()})
