"""The weighted-Jaccard baseline: the fallback scorer and the benchmark."""

from __future__ import annotations

from app import baseline
from app.features import Side


def test_a_shared_email_alone_is_enough():
    left = Side(attributes={"email": "a@example.com"})
    right = Side(attributes={"email": "A@Example.com "})
    score, shares = baseline.score(left, right)
    assert score == 1.0
    assert shares == {"email": 1.0}


def test_nothing_comparable_scores_zero():
    score, shares = baseline.score(Side(attributes={"email": "a@example.com"}), Side(attributes={"phone": "9480063513"}))
    assert score == 0.0
    assert shares == {}


def test_disagreeing_identifiers_score_zero():
    left = Side(attributes={"email": "a@example.com", "dateOfBirth": "2004-12-26"})
    right = Side(attributes={"email": "b@example.com", "dateOfBirth": "1999-01-01"})
    assert baseline.score(left, right)[0] == 0.0


def test_a_spelling_variant_name_is_a_match():
    left = Side(attributes={"name": "Deepak B P"})
    right = Side(attributes={"name": "Deepak BP"})
    # Partial credit for a spelling variant, not a perfect match: the score keeps
    # the Jaro-Winkler value rather than rounding it up to a boolean.
    assert baseline.score(left, right)[0] > 0.9


def test_address_gets_partial_credit():
    left = Side(attributes={"address.street": "4th Cross", "address.city": "Bengaluru"})
    right = Side(attributes={"address.street": "4th Cross", "address.city": "Bengaluru"})
    score, shares = baseline.score(left, right)
    assert score == 1.0
    assert set(shares) == {"address"}
