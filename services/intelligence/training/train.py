"""Train the link scorer and compare it with the weighted-Jaccard baseline.

Run from services/intelligence:

    python -m training.train --out model/links-v1.json

Nothing here runs in production: the model file is what ships. The comparison is
the point of the exercise, so the baseline is scored on exactly the same test
pairs and the numbers are written to training/metrics.json for the report.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app import baseline  # noqa: E402
from app.features import FEATURE_NAMES, vector  # noqa: E402
from training.dataset import build_pairs  # noqa: E402

TRAIN_PAIRS = 6000
TEST_PAIRS = 2000
# A person is used for training or for testing, never both.
TRAIN_SEED = 20261215
TEST_SEED = 20261216


def auc(scores: list[float], labels: list[int]) -> float:
    """Rank-based AUC: the chance a matching pair scores above a non-matching one."""
    positives = [s for s, y in zip(scores, labels) if y == 1]
    negatives = [s for s, y in zip(scores, labels) if y == 0]
    if not positives or not negatives:
        return 0.0
    wins = 0.0
    for p in positives:
        for n in negatives:
            wins += 1.0 if p > n else 0.5 if p == n else 0.0
    return wins / (len(positives) * len(negatives))


def precision_at(scores: list[float], labels: list[int], k: int) -> float:
    """Of the k highest-scoring pairs, how many really are the same person."""
    order = sorted(range(len(scores)), key=lambda i: scores[i], reverse=True)[:k]
    return sum(labels[i] for i in order) / max(1, len(order))


def precision_at_threshold(scores: list[float], labels: list[int], threshold: float) -> float:
    chosen = [i for i, s in enumerate(scores) if s >= threshold]
    if not chosen:
        return 0.0
    return sum(labels[i] for i in chosen) / len(chosen)


def recall_at_threshold(scores: list[float], labels: list[int], threshold: float) -> float:
    """Of every matching pair, how many score at or above threshold."""
    positives = [i for i, y in enumerate(labels) if y == 1]
    if not positives:
        return 0.0
    return sum(1 for i in positives if scores[i] >= threshold) / len(positives)


def average_precision(scores: list[float], labels: list[int]) -> float:
    """Area under the precision-recall curve, the summary that survives a low base rate.

    AUC barely moves when the positives get rare; average precision falls with them,
    which is why the prevalence report leans on it.
    """
    positives = sum(labels)
    if positives == 0:
        return 0.0
    ranked = sorted(zip(scores, labels), key=lambda pair: pair[0], reverse=True)
    total = 0.0
    hits = 0
    index = 0
    while index < len(ranked):
        # A tie group is one threshold, not an ordering. Splitting a group would let
        # arbitrary tie order decide the score, which is how a blind scorer ends up
        # looking perfect.
        end = index
        before = hits
        while end < len(ranked) and ranked[end][0] == ranked[index][0]:
            hits += ranked[end][1]
            end += 1
        precision = hits / end
        total += ((hits - before) / positives) * precision
        index = end
    return total


def evaluate(name: str, scores: list[float], labels: list[int], threshold: float) -> dict:
    return {
        "model": name,
        "auc": round(auc(scores, labels), 4),
        "precision_at_10": round(precision_at(scores, labels, 10), 4),
        "precision_at_threshold": round(precision_at_threshold(scores, labels, threshold), 4),
        "recall_at_threshold": round(recall_at_threshold(scores, labels, threshold), 4),
        "threshold": threshold,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="train the UIGS link scorer")
    parser.add_argument("--out", default="model/links-v1.json", help="where to write the trained model")
    parser.add_argument("--metrics", default="training/metrics.json", help="where to write the comparison")
    parser.add_argument("--threshold", type=float, default=0.6)
    parser.add_argument("--rounds", type=int, default=120)
    parser.add_argument("--depth", type=int, default=3)
    args = parser.parse_args()

    import xgboost as xgb

    train = build_pairs(TRAIN_PAIRS, TRAIN_SEED, first_person_id=0)
    # Test pairs come from a separate population so the numbers mean something.
    test = build_pairs(TEST_PAIRS, TEST_SEED, first_person_id=100_000)

    def matrix(pairs):
        return [vector(left, right) for left, right, _ in pairs], [label for _, _, label in pairs]

    x_train, y_train = matrix(train)
    x_test, y_test = matrix(test)

    dtrain = xgb.DMatrix(x_train, label=y_train, feature_names=list(FEATURE_NAMES))
    dtest = xgb.DMatrix(x_test, label=y_test, feature_names=list(FEATURE_NAMES))
    params = {
        "objective": "binary:logistic",
        "eval_metric": "auc",
        "max_depth": args.depth,
        "eta": 0.1,
        "subsample": 0.9,
        "colsample_bytree": 1.0,
        "min_child_weight": 2,
        "tree_method": "hist",
        "seed": TRAIN_SEED,
    }
    booster = xgb.train(params, dtrain, num_boost_round=args.rounds, evals=[(dtest, "test")], verbose_eval=False)

    model_scores = [float(s) for s in booster.predict(dtest)]
    baseline_scores = [baseline.score(left, right)[0] for left, right, _ in test]

    report = {
        "trained_on_pairs": len(train),
        "tested_on_pairs": len(test),
        "features": list(FEATURE_NAMES),
        "rounds": args.rounds,
        "depth": args.depth,
        "xgboost": evaluate("xgboost", model_scores, y_test, args.threshold),
        "baseline": evaluate("baseline", baseline_scores, y_test, args.threshold),
    }
    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    booster.save_model(out)
    metrics_path = Path(args.metrics)
    metrics_path.parent.mkdir(parents=True, exist_ok=True)
    metrics_path.write_text(json.dumps(report, indent=2) + "\n")

    print(f"trained on {len(train)} pairs, tested on {len(test)}")
    for name in ("baseline", "xgboost"):
        row = report[name]
        print(
            f"  {name:9s} auc={row['auc']:.4f}  p@10={row['precision_at_10']:.4f}  "
            f"precision@{args.threshold}={row['precision_at_threshold']:.4f}  "
            f"recall@{args.threshold}={row['recall_at_threshold']:.4f}"
        )
    print(f"model written to {out} ({out.stat().st_size / 1024:.0f} KB), metrics to {metrics_path}")
    print(f"auc gain over the baseline: {report['xgboost']['auc'] - report['baseline']['auc']:+.4f}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
