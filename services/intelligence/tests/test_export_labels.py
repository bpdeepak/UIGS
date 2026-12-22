"""The label exporter: ids that match the graph engine, claims that reach the features.

No database here. The exporter's SQL is two selects; what can be wrong is the id
derivation (a decision must resolve to the credential it points at) and the attribute
mapping (a claim spelled "emailAddress" must reach the feature called "email").
"""

from __future__ import annotations

import json

from app.features import FEATURE_NAMES, Side, vector
from training.export_labels import (
    attributes_from_subject,
    credential_id,
    examples,
    side_from_payload,
    sides_by_credential,
    write_jsonl,
)

# Produced by the graph engine's own derivation: derivedID("credential", eventID) with
# uuid.NewSHA1 over the same namespace (services/graph-engine/internal/graph/ids.go).
EVENT_ID = "0b6f5b0e-6f1f-4f0a-9b1a-2f2b1c3d4e5f"
GO_CREDENTIAL_ID = "faf7fb4c-3449-5373-afcd-68b67f97b0fa"


def test_credential_id_matches_the_graph_engine():
    assert credential_id(EVENT_ID) == GO_CREDENTIAL_ID


def test_attributes_from_subject_maps_the_spellings_a_credential_uses():
    got = attributes_from_subject(
        {
            "emailAddress": "a@example.com",
            "date_of_birth": "2004-12-26",
            "mobileNumber": "9480063513",
            "fullName": "Deepak B P",
            "address": {"city": "Bengaluru", "street": "4th Cross"},
            "id": "did:example:1",
            "type": ["VerifiableCredential"],
        }
    )
    assert got["email"] == "a@example.com"
    assert got["dateOfBirth"] == "2004-12-26"
    assert got["phone"] == "9480063513"
    assert got["name"] == "Deepak B P"
    assert got["address.city"] == "Bengaluru"
    assert "id" not in got and "type" not in got


def test_side_from_payload_reads_issuer_and_issuance_date():
    side = side_from_payload(
        {
            "issuer": "did:web:ramaiah.example",
            "issuanceDate": "2026-06-01T00:00:00Z",
            "credentialSubject": {"email": "a@example.com"},
        }
    )
    assert side.issuer == "did:web:ramaiah.example"
    assert side.issuance_date == "2026-06-01T00:00:00Z"
    assert side.attributes == {"email": "a@example.com"}


def test_side_from_payload_accepts_a_subject_list():
    side = side_from_payload({"credentialSubject": [{"email": "a@example.com"}]})
    assert side.attributes == {"email": "a@example.com"}


def test_examples_carry_the_label_and_the_same_vector_the_api_scores():
    events = [
        ("11111111-1111-4111-8111-111111111111", {"credentialSubject": {"email": "a@example.com", "name": "Deepak"}}),
        ("22222222-2222-4222-8222-222222222222", {"credentialSubject": {"email": "a@example.com", "name": "Deepak"}}),
    ]
    sides = sides_by_credential(events)
    first, second = credential_id(events[0][0]), credential_id(events[1][0])

    rows, stats = examples([("user-1", first, second, True)], sides)

    assert len(rows) == 1
    assert rows[0]["label"] == 1
    assert rows[0]["features"] == vector(sides[first], sides[second])
    assert len(rows[0]["features"]) == len(FEATURE_NAMES)
    assert stats == {"confirmed": 1, "rejected": 0, "skipped_missing_credential": 0}


def test_a_rejection_is_a_zero_and_a_missing_credential_is_skipped_not_guessed():
    events = [
        ("11111111-1111-4111-8111-111111111111", {"credentialSubject": {"email": "a@example.com"}}),
        ("22222222-2222-4222-8222-222222222222", {"credentialSubject": {"email": "b@example.com"}}),
    ]
    sides = sides_by_credential(events)
    first, second = credential_id(events[0][0]), credential_id(events[1][0])

    rows, stats = examples(
        [
            ("user-1", first, second, False),
            ("user-1", first, "not-a-credential-in-the-log", True),
        ],
        sides,
    )

    assert [row["label"] for row in rows] == [0]
    assert stats == {"confirmed": 0, "rejected": 1, "skipped_missing_credential": 1}


def test_write_jsonl_round_trips(tmp_path):
    rows = [{"label": 1, "features": [0.0] * len(FEATURE_NAMES), "user_id": "u"}]
    out = tmp_path / "nested" / "labels.jsonl"
    assert write_jsonl(out, rows) == 1
    assert json.loads(out.read_text().splitlines()[0]) == rows[0]


def test_sides_by_credential_keys_on_the_derived_id():
    events = [(EVENT_ID, {"credentialSubject": {"email": "a@example.com"}})]
    sides = sides_by_credential(events)
    assert set(sides) == {GO_CREDENTIAL_ID}
    assert isinstance(sides[GO_CREDENTIAL_ID], Side)
