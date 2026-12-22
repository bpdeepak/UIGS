"""The label exporter: ids that match the graph engine, claims that match production.

No database here. The exporter's SQL is three selects; what can be wrong is the id
derivation (a decision must resolve to the credential it points at) and the feature
input (a row trained on attributes production never computes teaches the scorer a
distribution it will not see at inference).

So the expected values below are not what seemed reasonable: they are what the graph
engine's own `Decompose` produced for the same payloads, printed by running it.
"""

from __future__ import annotations

import json

from app.features import FEATURE_NAMES, Side, vector
from training.export_labels import (
    credential_id,
    examples,
    flatten,
    go_json,
    oidc_to_vc,
    side_from_credential,
    sides_from_events,
    write_jsonl,
)

# Produced by the graph engine's own derivation: derivedID("credential", eventID) with
# uuid.NewSHA1 over the same namespace (services/graph-engine/internal/graph/ids.go).
EVENT_ID = "0b6f5b0e-6f1f-4f0a-9b1a-2f2b1c3d4e5f"
GO_CREDENTIAL_ID = "faf7fb4c-3449-5373-afcd-68b67f97b0fa"

# The payload the graph engine's Decompose was run on; the claims below are its output.
VC_PAYLOAD = {
    "issuer": {"id": "did:web:ramaiah.example", "name": "Ramaiah"},
    "issuanceDate": "2026-06-01T00:00:00Z",
    "credentialSubject": {
        "id": "did:example:subject",
        "fullName": "Deepak B P",
        "emailAddress": "deepak@example.com",
        "date_of_birth": "2004-12-26",
        "nationality": ["Indian", "Nepali"],
        "score": 91.5,
        "active": True,
        "blank": "   ",
        "address": {"city": "Bengaluru", "geo": {"lat": 12.9}},
        "emptyList": [],
    },
}
GO_VC_CLAIMS = {
    "active": "true",
    "address.city": "Bengaluru",
    "address.geo.lat": "12.9",
    "date_of_birth": "2004-12-26",
    "emailAddress": "deepak@example.com",
    "fullName": "Deepak B P",
    "nationality": '["Indian","Nepali"]',
    "score": "91.5",
}

OIDC_PAYLOAD = {
    "sub": "1234567890",
    "email": "a@example.com",
    "name": "Deepak",
    "given_name": "Deepak",
    "iss": "https://accounts.google.com",
    "picture": "https://x/y.png",
}
GO_OIDC_CLAIMS = {
    "email": "a@example.com",
    "given_name": "Deepak",
    "name": "Deepak",
    "picture": "https://x/y.png",
}


def test_credential_id_matches_the_graph_engine():
    assert credential_id(EVENT_ID) == GO_CREDENTIAL_ID


def test_flatten_matches_the_decomposer_on_a_real_credential():
    # Nested objects recurse, arrays become their JSON form, a blank value and the
    # subject id are dropped, and every key keeps its own spelling.
    assert flatten(VC_PAYLOAD["credentialSubject"]) == GO_VC_CLAIMS


def test_side_from_credential_reduces_an_issuer_object_to_its_id():
    side = side_from_credential(VC_PAYLOAD)
    assert side is not None
    assert side.issuer == "did:web:ramaiah.example"
    assert side.issuance_date == "2026-06-01T00:00:00Z"
    assert side.attributes == GO_VC_CLAIMS


def test_an_issuer_string_is_kept_as_it_is():
    side = side_from_credential({"issuer": "did:web:bank.example", "credentialSubject": {"email": "a@b.c"}})
    assert side is not None
    assert side.issuer == "did:web:bank.example"


def test_oidc_claims_match_the_decomposer():
    vc = oidc_to_vc(OIDC_PAYLOAD, "2026-12-22T12:00:00Z")
    side = side_from_credential(vc)
    assert side is not None
    assert side.issuer == "https://accounts.google.com"
    assert side.issuance_date == "2026-12-22T12:00:00Z"
    # sub becomes id, and the decomposer drops the subject id, so it is not a claim.
    assert side.attributes == GO_OIDC_CLAIMS


def test_a_subject_that_is_not_an_object_is_not_a_credential():
    # Decompose refuses such an event, so the graph never held this credential.
    assert side_from_credential({"credentialSubject": [{"email": "a@b.c"}]}) is None


def test_a_reset_row_yields_the_demo_credentials_the_decisions_point_at():
    carried = "33333333-3333-4333-8333-333333333333"
    events = [
        (
            "reset-event",
            "RESET",
            {"credentials": [{"event_id": carried, "payload": VC_PAYLOAD}], "links": []},
            "2026-12-22T12:00:00Z",
        )
    ]
    sides, unreadable = sides_from_events(events)
    assert unreadable == 0
    assert set(sides) == {credential_id(carried)}
    assert sides[credential_id(carried)].attributes == GO_VC_CLAIMS


def test_an_oidc_row_uses_the_event_time_as_its_issuance_date():
    events = [("44444444-4444-4444-8444-444444444444", "OIDC", OIDC_PAYLOAD, "2026-12-22T12:00:00Z")]
    sides, unreadable = sides_from_events(events)
    assert unreadable == 0
    side = sides[credential_id(events[0][0])]
    assert side.issuer == "https://accounts.google.com"
    assert side.issuance_date == "2026-12-22T12:00:00Z"


def test_unreadable_rows_are_counted_not_guessed():
    events = [("55555555-5555-4555-8555-555555555555", "VC", {"credentialSubject": [{"email": "a@b.c"}]}, "")]
    sides, unreadable = sides_from_events(events)
    assert sides == {}
    assert unreadable == 1


def test_examples_carry_the_label_and_the_same_vector_the_api_scores():
    first = credential_id("11111111-1111-4111-8111-111111111111")
    second = credential_id("22222222-2222-4222-8222-222222222222")
    sides = {
        first: side_from_credential({"credentialSubject": {"email": "a@example.com", "name": "Deepak"}}),
        second: side_from_credential({"credentialSubject": {"email": "a@example.com", "name": "Deepak"}}),
    }

    rows, stats = examples([("user-1", first, second, True)], sides)

    assert len(rows) == 1
    assert rows[0]["label"] == 1
    assert rows[0]["features"] == vector(sides[first], sides[second])
    assert len(rows[0]["features"]) == len(FEATURE_NAMES)
    assert stats == {"confirmed": 1, "rejected": 0, "skipped_missing_credential": 0}


def test_a_rejection_is_a_zero_and_a_missing_credential_is_skipped():
    first = credential_id("11111111-1111-4111-8111-111111111111")
    second = credential_id("22222222-2222-4222-8222-222222222222")
    sides = {
        first: side_from_credential({"credentialSubject": {"email": "a@example.com"}}),
        second: side_from_credential({"credentialSubject": {"email": "b@example.com"}}),
    }

    rows, stats = examples(
        [("user-1", first, second, False), ("user-1", first, "not-a-credential-in-the-log", True)],
        sides,
    )

    assert [row["label"] for row in rows] == [0]
    assert stats == {"confirmed": 0, "rejected": 1, "skipped_missing_credential": 1}


def test_a_same_person_pair_scores_like_production():
    # Two credentials that share an email and a name, as the graph engine would hold them:
    # the vector has to look like a match, not like the all-zero side the first version
    # of this exporter produced.
    left = side_from_credential(
        {"issuer": {"id": "did:web:ramaiah.example"}, "credentialSubject": {"email": "a@example.com", "name": "Deepak"}}
    )
    right = side_from_credential(
        {"issuer": {"id": "did:web:ramaiah.example"}, "credentialSubject": {"email": "a@example.com", "name": "Deepak"}}
    )
    features = dict(zip(FEATURE_NAMES, vector(left, right)))
    assert features["email_match"] == 1.0
    assert features["shared_issuer"] == 1.0
    assert features["attribute_overlap"] == 1.0


def test_write_jsonl_round_trips(tmp_path):
    rows = [{"label": 1, "features": [0.0] * len(FEATURE_NAMES), "user_id": "u"}]
    out = tmp_path / "nested" / "labels.jsonl"
    assert write_jsonl(out, rows) == 1
    assert json.loads(out.read_text().splitlines()[0]) == rows[0]


def test_sides_are_keyed_on_the_derived_id():
    events = [(EVENT_ID, "VC", {"credentialSubject": {"email": "a@example.com"}}, "")]
    sides, _ = sides_from_events(events)
    assert set(sides) == {GO_CREDENTIAL_ID}
    assert isinstance(sides[GO_CREDENTIAL_ID], Side)


# Printed by running json.Marshal on this value inside the graph engine's module.
GO_JSON_EXPECTED = '{"a":"x\\u0026y","b":"\\u003cz\\u003e","list":["p\\u003cq","r\\u0026s"],"nested":{"a":true,"z":1}}'
GO_JSON_VALUE = {"b": "<z>", "a": "x&y", "list": ["p<q", "r&s"], "nested": {"z": 1, "a": True}}


def test_json_claims_are_marshalled_like_go():
    # json.Marshal sorts keys at every level and escapes <, > and &; Python's json does neither.
    assert go_json(GO_JSON_VALUE) == GO_JSON_EXPECTED


def test_go_json_writes_non_english_text_through_as_itself():
    # Go does not escape non-ASCII, and json.dumps does by default. A name or an address
    # that reached the model as "Jos\u00e9" instead of "José" would be a different
    # string from the one production computes for the same credential, so the feature
    # built from it would be skewed for exactly the users whose text is not English.
    assert go_json(["José"]) == '["José"]'
    assert go_json({"name": "José", "city": "北京市"}) == '{"city":"北京市","name":"José"}'
    # Inside an array claim, which is where scalar_string sends it.
    assert go_json(["Müller", "Ångström"]) == '["Müller","Ångström"]'


def test_go_json_still_escapes_the_html_and_line_separator_characters():
    # Dropping ensure_ascii must not drop Go's other escapes: <, > and & keep the
    # HTML escaping, and the two JavaScript line separators are always escaped.
    assert go_json("<a>&b</a>") == r'"\u003ca\u003e\u0026b\u003c/a\u003e"'
    assert go_json("a\u2028b") == '"a\\u2028b"'
    assert go_json("a\u2029b") == '"a\\u2029b"'


def test_flatten_uses_the_go_json_form_for_an_array_claim():
    # A map is flattened into dot-notation claims; an array is not, so it keeps its JSON form.
    assert flatten({"tags": [{"b": "<z>", "a": "x&y"}]}) == {
        "tags": '[{"a":"x\\u0026y","b":"\\u003cz\\u003e"}]'
    }
    assert flatten({"tags": {"b": "<z>", "a": "x&y"}}) == {"tags.a": "x&y", "tags.b": "<z>"}
