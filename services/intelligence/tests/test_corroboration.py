"""The corroboration rule: two different facts, or the pair is held back.

These tests exist because the rule is the whole point of the change: a high score
alone used to be enough, and on thin documents that was wrong about half the time.
"""

from __future__ import annotations

import pytest

from app import corroboration


def values(**overrides: float) -> dict[str, float]:
    """A pair that agrees on nothing, with the named features set."""
    base = {
        "email_match": 0.0,
        "phone_match": 0.0,
        "name_similarity": 0.0,
        "address_similarity": 0.0,
        "dob_match": 0.0,
        "shared_issuer": 0.0,
        "issued_together": 0.0,
        "attribute_overlap": 0.0,
    }
    base.update(overrides)
    return base


def test_two_different_facts_corroborate():
    assert corroboration.corroborated(values(name_similarity=1.0, email_match=1.0))
    assert corroboration.corroborated(values(name_similarity=1.0, dob_match=1.0))
    assert corroboration.corroborated(values(dob_match=1.0, address_similarity=0.8))


def test_one_fact_alone_is_not_enough():
    assert not corroboration.corroborated(values(name_similarity=1.0))
    assert not corroboration.corroborated(values(email_match=1.0))
    assert not corroboration.corroborated(values(dob_match=1.0))
    assert not corroboration.corroborated(values(address_similarity=1.0))


def test_the_same_fact_twice_is_one_signal():
    # An email and a phone number are both how to reach someone: a document that
    # carries both is one record of that, so it must not count as two signals.
    assert corroboration.agreeing_signals(values(email_match=1.0, phone_match=1.0)) == {"contact"}
    assert not corroboration.corroborated(values(email_match=1.0, phone_match=1.0))


def test_a_derived_feature_is_not_a_signal():
    # attribute_overlap is a summary of the other features: counting it would be
    # counting the same fact again.
    assert corroboration.agreeing_signals(values(email_match=1.0, attribute_overlap=1.0)) == {"contact"}


def test_provenance_is_not_an_identity_signal():
    # Two documents from the same issuer, issued the same week, say nothing about
    # who they are about.
    assert corroboration.agreeing_signals(values(shared_issuer=1.0, issued_together=1.0)) == set()


def test_a_weak_spelling_does_not_count_as_the_same_name():
    assert "name" not in corroboration.agreeing_signals(values(name_similarity=0.6))
    assert "name" in corroboration.agreeing_signals(values(name_similarity=0.95))


@pytest.mark.parametrize("value", [0.0, 0.59])
def test_a_partial_address_is_not_agreement(value):
    assert "address" not in corroboration.agreeing_signals(values(address_similarity=value))


def test_the_rule_needs_two_families_and_says_which():
    got = corroboration.agreeing_signals(values(name_similarity=0.99, address_similarity=0.75, dob_match=1.0))
    assert got == {"name", "address", "birth"}
    assert corroboration.MIN_SIGNALS == 2
