"""Turns a score into the explanation the dashboard shows.

Both scorers answer with "how much did each feature move this pair", which is
what lets the UI say *why* two credentials look like the same person. The model
brings its own values (TreeSHAP); the baseline's weights are split the same way,
so the panel looks identical whichever scorer answered.
"""

from __future__ import annotations

from app.features import FEATURE_NAMES
from app.schemas import Contribution

# BASELINE_FEATURES maps the baseline's attribute families onto feature names.
BASELINE_FEATURES = {
    "email": "email_match",
    "phone": "phone_match",
    "name": "name_similarity",
    "address": "address_similarity",
    "dob": "dob_match",
}

# MIN_SHARE hides noise: a feature that moved the score by less than a percent
# would only clutter the bars.
MIN_SHARE = 0.01


def contributions(values: dict[str, float], weights: dict[str, float]) -> list[Contribution]:
    """Build the ranked explanation from feature values and their signed weights."""
    total = sum(abs(weight) for weight in weights.values())
    if total == 0:
        return []
    out = [
        Contribution(feature=name, value=round(values.get(name, 0.0), 4), weight=round(weight / total, 4))
        for name, weight in weights.items()
        if abs(weight) / total >= MIN_SHARE
    ]
    out.sort(key=lambda item: abs(item.weight), reverse=True)
    return out


def from_baseline(values: dict[str, float], shares: dict[str, float]) -> list[Contribution]:
    """Explain a baseline score: each family's share belongs to its feature."""
    weights = {BASELINE_FEATURES[family]: share for family, share in shares.items() if family in BASELINE_FEATURES}
    return contributions(values, weights)


def from_model(values: dict[str, float], shap: dict[str, float]) -> list[Contribution]:
    """Explain a model score with its TreeSHAP values."""
    ordered = {name: shap[name] for name in FEATURE_NAMES if name in shap}
    return contributions(values, ordered)
