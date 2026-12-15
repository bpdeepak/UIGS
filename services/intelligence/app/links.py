"""Link scoring: which of the caller's credentials look like the same person."""

from __future__ import annotations

import logging
import math

from app import corroboration
from app.model import LinkModel
from app.schemas import Pair, Score

logger = logging.getLogger(__name__)


class LinkService:
    """Scores candidate pairs and marks the ones worth suggesting."""

    def __init__(self, model: LinkModel, threshold: float, max_pairs: int) -> None:
        self._model = model
        self._threshold = threshold
        self._max_pairs = max_pairs

    @property
    def model_name(self) -> str:
        return self._model.name

    @property
    def threshold(self) -> float:
        return self._threshold

    def score(self, pairs: list[Pair], threshold: float | None = None) -> list[Score]:
        """Score every pair, keeping the order the caller sent.

        Pairs beyond max_pairs are dropped rather than refused: the caller sends
        the pairs it most wants scored first, and one oversized request must not
        turn into a 500.
        """
        cutoff = self._threshold if threshold is None else threshold
        kept = pairs[: self._max_pairs]
        if len(pairs) > len(kept):
            logger.warning("dropping %d pairs beyond the limit of %d", len(pairs) - len(kept), self._max_pairs)
        out: list[Score] = []
        for pair in kept:
            raw, contributions, values = self._model.score_with_features(pair.left, pair.right)
            score = clamp(raw)
            # A score clears the threshold and says nothing checkable about why. A pair
            # with one kind of evidence is held back, not shown low: the prevalence
            # measurement says a thin pair that fires is right about half the time.
            suggested = score >= cutoff and corroboration.corroborated(values)
            if score >= cutoff and not suggested:
                logger.info(
                    "holding back a thin pair",
                    extra={"pair_id": pair.pair_id, "score": round(score, 4),
                           "signals": sorted(corroboration.agreeing_signals(values))},
                )
            out.append(
                Score(
                    pair_id=pair.pair_id,
                    score=round(score, 4),
                    above_threshold=suggested,
                    contributions=contributions,
                )
            )
        return out


def clamp(score: float) -> float:
    """A score is always a finite number in [0, 1]: a NaN would serialise to invalid JSON."""
    if math.isnan(score):
        return 0.0
    return min(1.0, max(0.0, score))
