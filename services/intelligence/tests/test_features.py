"""Feature extraction: the numbers the model and the baseline both read."""

from __future__ import annotations

import pytest

from app.features import FEATURE_NAMES, Side, canonical, features, jaro, jaro_winkler, parse_date, vector


def test_jaro_winkler_known_values():
    assert jaro_winkler("martha", "martha") == 1.0
    # The classic worked example from the Winkler paper.
    assert round(jaro_winkler("MARTHA", "MARHTA"), 3) == 0.961
    assert jaro_winkler("", "deepak") == 0.0


def test_jaro_bounds_and_symmetry():
    for a, b in [("deepak", "deepa"), ("nair", "nai"), ("a", "b")]:
        assert 0.0 <= jaro(a, b) <= 1.0
        assert jaro(a, b) == pytest.approx(jaro(b, a))


def test_canonical_folds_spelling_variants():
    assert canonical("given_name") == canonical("givenName") == "givenname"
    assert canonical(" Date-Of-Birth ") == "dateofbirth"


def test_parse_date_accepts_the_formats_credentials_use():
    assert parse_date("2004-12-26") is not None
    assert parse_date("2004/12/26") is not None
    assert parse_date("26 December 2004") is not None
    assert parse_date("not a date") is None


def test_same_person_scores_high_on_every_identifier(deepak):
    other = Side(
        attributes={"email": "DeepakBP1817@gmail.com", "fullName": "B P Deepak", "dateOfBirth": "2004/12/26"},
        issuer="did:web:employer.example",
        issuance_date="2025-01-05",
    )
    got = features(deepak, other)
    assert got["email_match"] == 1.0
    assert got["name_similarity"] > 0.9
    assert got["dob_match"] == 1.0
    assert got["shared_issuer"] == 0.0


def test_phone_matches_on_the_last_ten_digits(deepak):
    other = Side(attributes={"phone": "9480063513"})
    assert features(deepak, other)["phone_match"] == 1.0
    # A different number with the same tail must not match.
    assert features(deepak, Side(attributes={"phone": "+91 84800 63513"}))["phone_match"] == 0.0


def test_missing_values_never_match():
    empty = Side(attributes={})
    got = features(empty, Side(attributes={"email": "a@b.c"}))
    assert got["email_match"] == 0.0
    assert got["name_similarity"] == 0.0
    assert got["attribute_overlap"] == 0.0


def test_vector_follows_feature_names_order(deepak):
    values = vector(deepak, deepak)
    assert len(values) == len(FEATURE_NAMES)
    assert all(0.0 <= v <= 1.0 for v in values)
