"""Measure the link scorer at the base rate real candidate sets have.

Run from services/intelligence:

    python -m training.evaluate --model model/links-v1.json

The training comparison in training/train.py scores an even split of matching and
non-matching pairs. That number answers "can it tell these two apart", not "will the
suggestion panel be right". A real candidate set holds one or two true matches among
twenty documents, so a model that is right half the time on an even split can still
be wrong most of the time when it fires in production.

This module builds candidate sets at that base rate (5% by default), scores them
with the same model that ships, and reports precision, recall, the precision-recall
curve and average precision at that prevalence, next to the balanced numbers. It
measures three document shapes so the answer is not one shape's answer. Nothing here
tunes the threshold: the operating point is the one the service ships, and the curve
is printed around it.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import baseline, corroboration  # noqa: E402
from app.features import FEATURE_NAMES, features, vector  # noqa: E402
from training.dataset import SHAPES, Shape, build_candidate_sets, build_pairs  # noqa: E402
from training.train import average_precision, precision_at_threshold, recall_at_threshold  # noqa: E402

SETS_PER_SHAPE = 300
SET_SIZE = 20
MATCH_RATE = 0.05
BALANCED_PAIRS = 2000
SEED = 20261217
# The curve is reported on a fixed grid so two runs are comparable. It is a
# measurement, not a search for a nicer number.
CURVE = (0.05, 0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 0.95)


def pr_curve(scores: list[float], labels: list[int]) -> list[dict]:
    """Precision and recall at each threshold in CURVE, plus how many pairs fire."""
    curve = []
    for threshold in CURVE:
        fired = sum(1 for s in scores if s >= threshold)
        curve.append(
            {
                "threshold": threshold,
                "precision": round(precision_at_threshold(scores, labels, threshold), 4),
                "recall": round(recall_at_threshold(scores, labels, threshold), 4),
                "pairs_fired": fired,
            }
        )
    return curve


def top1_hit_rate(sets: list[list[float]], labels: list[list[int]]) -> float:
    """Share of candidate sets whose best-scoring candidate really is the match."""
    hits = sum(1 for scores, ys in zip(sets, labels) if scores and ys[scores.index(max(scores))] == 1)
    return hits / max(1, len(sets))


def false_positives_per_set(sets: list[list[float]], labels: list[list[int]], threshold: float) -> float:
    """How many wrong suggestions one screen shows, on average, at this threshold."""
    wrong = sum(
        1
        for scores, ys in zip(sets, labels)
        for score, label in zip(scores, ys)
        if score >= threshold and label == 0
    )
    return wrong / max(1, len(sets))


def screens_with_a_suggestion(sets: list[list[float]], labels: list[list[int]], threshold: float) -> dict:
    """How the panel behaves screen by screen: empty, right, or wrong.

    After the corroboration rule a held-back pair scores 0.0, so a screen can end up
    with nothing on it at all. That is the cost the aggregate numbers hide.
    """
    empty = right = wrong = 0
    for scores, ys in zip(sets, labels):
        fired = [(s, y) for s, y in zip(scores, ys) if s >= threshold]
        if not fired:
            empty += 1
        elif any(y == 1 for _, y in fired):
            right += 1
        else:
            wrong += 1
    total = max(1, len(sets))
    return {
        "screens_empty": round(empty / total, 4),
        "screens_with_the_match": round(right / total, 4),
        "screens_wrong_only": round(wrong / total, 4),
    }


def flat(sets: list[list[float]], labels: list[list[int]]) -> tuple[list[float], list[int]]:
    return [s for row in sets for s in row], [y for row in labels for y in row]


def score_pairs(model, pairs: list[tuple]) -> list[float]:
    """Score with the shipped model, one batched predict instead of one per pair."""
    if model is None:
        return [baseline.score(left, right)[0] for left, right, _ in pairs]
    import xgboost as xgb

    matrix = xgb.DMatrix([vector(left, right) for left, right, _ in pairs], feature_names=list(FEATURE_NAMES))
    return [float(s) for s in model.predict(matrix)]


def apply_corroboration(pairs: list[tuple], scores: list[float], threshold: float) -> tuple[list[float], int]:
    """Hold back pairs that clear the threshold on fewer than two independent signals.

    A held-back pair scores 0.0, which is what the panel does with it: it is not shown
    at all, so it neither counts as a suggestion nor takes a place above a real one.
    """
    held = 0
    out = []
    for (left, right, _), score in zip(pairs, scores):
        if score >= threshold and not corroboration.corroborated(features(left, right)):
            held += 1
            out.append(0.0)
            continue
        out.append(score)
    return out, held


def measure(name: str, sets: list[list[tuple]], model, threshold: float, rule: bool = False) -> dict:
    # One predict for the whole shape, then cut it back into sets: scoring pair by
    # pair would spend the measurement's time in per-call overhead.
    pairs = [pair for one_set in sets for pair in one_set]
    scored = score_pairs(model, pairs)
    held = 0
    if rule:
        scored, held = apply_corroboration(pairs, scored, threshold)
    rows, labels, at = [], [], 0
    for one_set in sets:
        rows.append(scored[at : at + len(one_set)])
        labels.append([label for _, _, label in one_set])
        at += len(one_set)
    scores, flat_labels = flat(rows, labels)
    positives = sum(flat_labels)
    return {
        "dataset": name,
        "candidate_sets": len(sets),
        "pairs": len(scores),
        "positives": positives,
        "prevalence": round(positives / max(1, len(scores)), 4),
        "average_precision": round(average_precision(scores, flat_labels), 4),
        "precision_at_threshold": round(precision_at_threshold(scores, flat_labels, threshold), 4),
        "recall_at_threshold": round(recall_at_threshold(scores, flat_labels, threshold), 4),
        "top1_hit_rate": round(top1_hit_rate(rows, labels), 4),
        "false_positives_per_set": round(false_positives_per_set(rows, labels, threshold), 2),
        "suggestions": sum(1 for s in scores if s >= threshold),
        "held_back": held,
        **screens_with_a_suggestion(rows, labels, threshold),
        "curve": pr_curve(scores, flat_labels),
    }


def balanced(name: str, shape: Shape, model, threshold: float) -> dict:
    """The same model on an even split, for comparison with the low-prevalence rows."""
    pairs = build_pairs(BALANCED_PAIRS, SEED + 1, first_person_id=200_000, shape=shape)
    scores = score_pairs(model, pairs)
    labels = [label for _, _, label in pairs]
    return {
        "dataset": f"{name} (balanced 50/50)",
        "pairs": len(scores),
        "prevalence": round(sum(labels) / len(labels), 4),
        "average_precision": round(average_precision(scores, labels), 4),
        "precision_at_threshold": round(precision_at_threshold(scores, labels, threshold), 4),
        "recall_at_threshold": round(recall_at_threshold(scores, labels, threshold), 4),
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="measure the link scorer at a realistic base rate")
    parser.add_argument("--model", default="model/links-v1.json", help="the model that ships")
    parser.add_argument("--out", default="training/prevalence.json", help="where to write the report")
    parser.add_argument("--threshold", type=float, default=0.6, help="the threshold the service ships")
    parser.add_argument("--sets", type=int, default=SETS_PER_SHAPE)
    args = parser.parse_args()

    import xgboost as xgb

    booster = xgb.Booster()
    booster.load_model(args.model)
    if tuple(booster.feature_names or ()) != FEATURE_NAMES:
        raise SystemExit(f"{args.model} was trained on {booster.feature_names}, this build expects {list(FEATURE_NAMES)}")

    report = {
        "threshold": args.threshold,
        "set_size": SET_SIZE,
        "match_rate": MATCH_RATE,
        "sets_per_shape": args.sets,
        "seed": SEED,
        "model": args.model,
        "rows": [],
    }
    for shape in SHAPES:
        sets = build_candidate_sets(
            args.sets, SEED, first_person_id=100_000, shape=shape, set_size=SET_SIZE, match_rate=MATCH_RATE
        )
        for rule, suffix in ((False, ""), (True, " + corroboration")):
            report["rows"].append(
                {"model": "xgboost", **measure(shape.name + suffix, sets, booster, args.threshold, rule)}
            )
            report["rows"].append(
                {"model": "baseline", **measure(shape.name + suffix, sets, None, args.threshold, rule)}
            )
        report["rows"].append({"model": "xgboost", **balanced(shape.name, shape, booster, args.threshold)})
        report["rows"].append({"model": "baseline", **balanced(shape.name, shape, None, args.threshold)})

    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(report, indent=2) + "\n")

    print(f"threshold {args.threshold}, {args.sets} sets of {SET_SIZE} per shape, {MATCH_RATE:.0%} matches")
    print(
        f"{'model':9s} {'dataset':30s} {'prev':>6s} {'AP':>6s} {'prec':>6s} {'rec':>6s} "
        f"{'top1':>6s} {'FP/set':>6s} {'shown':>6s} {'held':>5s}"
    )
    for row in report["rows"]:
        print(
            f"{row['model']:9s} {row['dataset']:30s} {row['prevalence']:6.3f} "
            f"{row['average_precision']:6.3f} {row['precision_at_threshold']:6.3f} "
            f"{row['recall_at_threshold']:6.3f} {row.get('top1_hit_rate', float('nan')):6.3f} "
            f"{row.get('false_positives_per_set', float('nan')):6.2f} "
            f"{row.get('suggestions', 0):6d} {row.get('held_back', 0):5d}"
        )
    print(f"report written to {out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
