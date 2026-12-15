"""The low-prevalence report has to measure what it claims to measure.

A report that says "precision is 0.56 at a 5% base rate" is only worth reading if
the sets really are 5% matches and the metrics behave on scores we know the answer
for. These tests pin both, on small sets so they stay fast.
"""

from __future__ import annotations

import pytest

from training import evaluate
from training.dataset import SHAPES, build_candidate_sets


def test_candidate_sets_have_the_base_rate_they_claim():
    sets = build_candidate_sets(20, seed=7, shape=SHAPES[0], set_size=20, match_rate=0.05)
    assert len(sets) == 20
    for one_set in sets:
        assert len(one_set) == 20
        assert sum(label for _, _, label in one_set) == 1


def test_a_higher_match_rate_gives_more_matches():
    sets = build_candidate_sets(5, seed=8, shape=SHAPES[0], set_size=20, match_rate=0.2)
    assert all(sum(label for _, _, label in one_set) == 4 for one_set in sets)


def test_a_perfect_ranking_has_average_precision_one():
    assert evaluate.average_precision([0.9, 0.8, 0.1, 0.05], [1, 1, 0, 0]) == 1.0


def test_a_blind_scorer_scores_its_own_prevalence():
    # Every pair scores the same: precision is the base rate, and average precision
    # must say so instead of looking respectable.
    scores = [0.7] * 20
    labels = [1] + [0] * 19
    assert evaluate.average_precision(scores, labels) == pytest.approx(1 / 20)


def test_the_curve_is_a_curve():
    scores = [0.95, 0.62, 0.6, 0.4, 0.2]
    labels = [1, 0, 1, 0, 0]
    curve = evaluate.pr_curve(scores, labels)
    assert [point["threshold"] for point in curve] == list(evaluate.CURVE)
    recalls = [point["recall"] for point in curve]
    assert recalls == sorted(recalls, reverse=True)
    assert all(0.0 <= point["precision"] <= 1.0 for point in curve)


def test_top1_hit_rate_ignores_where_the_rest_landed():
    rows = [[0.9, 0.2], [0.1, 0.8]]
    labels = [[1, 0], [1, 0]]
    # The first set's best candidate is the match, the second's is a stranger.
    assert evaluate.top1_hit_rate(rows, labels) == 0.5


def test_false_positives_per_set_counts_only_wrong_suggestions():
    rows = [[0.9, 0.7, 0.1], [0.8, 0.2, 0.1]]
    labels = [[1, 0, 0], [0, 0, 0]]
    # One wrong suggestion in the first set, one in the second, two sets.
    assert evaluate.false_positives_per_set(rows, labels, 0.6) == 1.0
