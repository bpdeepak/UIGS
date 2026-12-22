"""Turn the graph's own confirm/reject answers into labelled pairs for retraining.

Phase 4 trains the scorer on a synthetic population because a new graph has no
answers yet. The demo account and real users do produce answers: `confirmLink` and
`rejectLink` write a row to `link_decisions` (and a LINK event to the audit log), and
this script turns those rows into the same feature vectors the scorer sees in
production, with the user's answer as the label.

Run from services/intelligence, against the audit log:

    python -m training.export_labels --database-url "$POSTGRES_URL" --out training/labels.jsonl

The output is one JSON object per line, ready for a trainer that accepts real labels.
`training/train.py` does not read this file yet: teaching it to mix real labels with
the synthetic population is a separate change, because it changes the shipped model.

The features must be the ones production computes, or a model trained here learns a
distribution it never sees at inference. So this file mirrors the graph engine rather
than approximating it: `flatten` and `scalar_string` follow
`services/graph-engine/internal/graph/decomposer.go`, `oidc_to_vc` follows `oidcToVC`
there, and an issuer object is reduced to its `id` the way `issuerFields` does it. The
tests pin the result against output produced by the Go code itself.

Nothing here invents a label. A decision whose credential cannot be read from the log
is counted and skipped, never guessed.
"""

from __future__ import annotations

import argparse
import json
import sys
import uuid
from pathlib import Path
from typing import Any, Iterable

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app.features import FEATURE_NAMES, Side, vector  # noqa: E402

# The graph engine names a credential after the event that created it, with UUIDv5 over
# this namespace (services/graph-engine/internal/graph/ids.go). Deriving the same id here
# is what lets a decision's source_id and target_id be resolved back to a credential.
ID_SPACE = uuid.UUID("9c25bd4b-8aa6-4244-9b76-924dec8bb63f")

# OIDC ID-token claims the graph engine copies into a credential subject (oidcToVC).
_OIDC_CLAIMS = ("sub", "email", "name", "given_name", "family_name", "picture")


def credential_id(event_id: str) -> str:
    """The node id the graph engine gives the credential created by this event."""
    return str(uuid.uuid5(ID_SPACE, "credential\x00" + event_id))


def is_empty_value(value: Any) -> bool:
    """models.IsEmptyValue: a blank value must not contradict a real one."""
    if value is None:
        return True
    if isinstance(value, str):
        return value.strip() == ""
    if isinstance(value, list):
        return len(value) == 0
    return False


# Go's json.Marshal escapes these three inside strings, which Python's json does not,
# and it always escapes the two line separators JavaScript treats as newlines.
_GO_JSON_ESCAPES = str.maketrans(
    {"<": "\\u003c", ">": "\\u003e", "&": "\\u0026", "\u2028": "\\u2028", "\u2029": "\\u2029"}
)


def go_json(value: Any) -> str:
    """json.Marshal's shape: compact, keys sorted at every level, HTML-escaped.

    Non-ASCII text is written through as itself, as Go does: json.dumps would escape it
    by default, and a claim holding "José" or "北京市" would then reach the model as
    "Jos\u00e9" and "\u5317\u4eac\u5e02", a different string from the one production
    computes for the same credential.

    Known difference: a float large enough for an exponent (1e20 and up) is written
    in plain form by Go and with an exponent by Python, so such a claim would not
    match byte for byte. Claims of that size do not occur in identity documents.
    """
    return json.dumps(value, separators=(",", ":"), sort_keys=True, ensure_ascii=False).translate(_GO_JSON_ESCAPES)


def scalar_string(value: Any) -> str:
    """decomposer.scalarString: strings as they are, arrays as their JSON form."""
    if isinstance(value, str):
        return value
    if isinstance(value, bool):
        return "true" if value else "false"
    if isinstance(value, int):
        return str(value)
    if isinstance(value, float):
        # Go formats with strconv.FormatFloat(f, 'f', -1, 64): shortest round-trip, no exponent.
        return str(int(value)) if value.is_integer() else repr(value)
    return go_json(value)


def flatten(obj: dict[str, Any], prefix: str = "") -> dict[str, str]:
    """decomposer.flatten: nested objects become dot-notation claims, the subject id is dropped."""
    claims: dict[str, str] = {}
    for key, raw in obj.items():
        attribute = key if prefix == "" else f"{prefix}.{key}"
        if attribute == "id" or is_empty_value(raw):
            continue
        if isinstance(raw, dict):
            claims.update(flatten(raw, attribute))
            continue
        claims[attribute] = scalar_string(raw)
    return claims


def issuer_fields(value: Any) -> tuple[str, str]:
    """decomposer.issuerFields: an issuer object keeps its id; the display name is not a feature."""
    if isinstance(value, str):
        return value, ""
    if isinstance(value, dict):
        identifier = value.get("id")
        name = value.get("name")
        return (identifier if isinstance(identifier, str) else "", name if isinstance(name, str) else "")
    return "", ""


def oidc_to_vc(payload: dict[str, Any], issued_at: str) -> dict[str, Any]:
    """decomposer.oidcToVC: an ID-token claim map shaped like a credential."""
    subject: dict[str, Any] = {}
    for claim in _OIDC_CLAIMS:
        if payload.get(claim) is not None:
            subject[claim] = payload[claim]
    if "sub" in subject:
        subject["id"] = subject.pop("sub")
    issuer = payload.get("iss")
    return {
        "type": ["VerifiableCredential", "OIDCCredential"],
        "issuer": issuer if isinstance(issuer, str) and issuer else "unknown",
        "issuanceDate": issued_at,
        "credentialSubject": subject,
    }


def side_from_credential(payload: dict[str, Any]) -> Side | None:
    """One credential as the Side the scorer is given, or None if the graph engine would reject it."""
    subject = payload.get("credentialSubject")
    if not isinstance(subject, dict):
        # Decompose refuses an event whose credentialSubject is missing or not an object,
        # so a list subject is not a credential the graph ever held.
        return None
    issuer, _ = issuer_fields(payload.get("issuer"))
    issuance = payload.get("issuanceDate")
    return Side(
        attributes=flatten(subject),
        issuer=issuer,
        issuance_date=issuance if isinstance(issuance, str) else "",
    )


def sides_from_events(
    events: Iterable[tuple[str, str, dict[str, Any], str]],
) -> tuple[dict[str, Side], int]:
    """Audit-log rows -> credential id to Side, plus how many rows could not be read.

    Each row is (event_id, source_type, raw_payload, created_at). A RESET row carries
    every demo credential with the id the decisions point at, which is the only place
    those ids exist: the demo's credentials are not ingestion events of their own.
    """
    sides: dict[str, Side] = {}
    unreadable = 0
    for event_id, source_type, payload, created_at in events:
        if source_type == "RESET":
            for carried in payload.get("credentials") or []:
                if not isinstance(carried, dict):
                    continue
                carried_id = carried.get("event_id")
                carried_payload = carried.get("payload")
                if not isinstance(carried_id, str) or not isinstance(carried_payload, dict):
                    continue
                side = side_from_credential(carried_payload)
                if side is None:
                    unreadable += 1
                    continue
                sides[credential_id(carried_id)] = side
            continue
        if source_type == "OIDC":
            payload = oidc_to_vc(payload, created_at)
        side = side_from_credential(payload)
        if side is None:
            unreadable += 1
            continue
        sides[credential_id(event_id)] = side
    return sides, unreadable


def examples(
    decisions: Iterable[tuple[str, str, str, bool]],
    sides: dict[str, Side],
) -> tuple[list[dict[str, Any]], dict[str, int]]:
    """Decision rows -> labelled feature vectors, plus what was skipped and why."""
    out: list[dict[str, Any]] = []
    stats = {"confirmed": 0, "rejected": 0, "skipped_missing_credential": 0}
    for user_id, source_id, target_id, confirmed in decisions:
        left, right = sides.get(source_id), sides.get(target_id)
        if left is None or right is None:
            stats["skipped_missing_credential"] += 1
            continue
        out.append(
            {
                "user_id": str(user_id),
                "source_id": source_id,
                "target_id": target_id,
                "label": 1 if confirmed else 0,
                "features": vector(left, right),
            }
        )
        stats["confirmed" if confirmed else "rejected"] += 1
    return out, stats


DECISIONS_SQL = "SELECT user_id, source_id, target_id, confirmed FROM link_decisions"
# RESET rows carry the demo's credentials, which no other row holds.
EVENTS_SQL = (
    "SELECT event_id, source_type, raw_payload, created_at FROM ingestion_events "
    "WHERE source_type IN ('VC', 'OIDC', 'RESET')"
)


def _timestamp(value: Any) -> str:
    """Go's time.RFC3339, which is what oidcToVC is given for a sign-in."""
    if value is None:
        return ""
    return value.strftime("%Y-%m-%dT%H:%M:%SZ") if value.tzinfo is None else value.isoformat()


def load(database_url: str) -> tuple[list[tuple[str, str, str, bool]], list[tuple[str, str, dict[str, Any], str]]]:
    """Read both sides out of Postgres. psycopg is a development dependency only."""
    import psycopg  # noqa: PLC0415  (offline tooling; the service image does not ship it)

    with psycopg.connect(database_url) as conn, conn.cursor() as cur:
        cur.execute(DECISIONS_SQL)
        decisions = [(str(u), str(s), str(t), bool(c)) for u, s, t, c in cur.fetchall()]
        cur.execute(EVENTS_SQL)
        events = [(str(e), str(kind), payload or {}, _timestamp(at)) for e, kind, payload, at in cur.fetchall()]
    return decisions, events


def write_jsonl(path: Path, rows: Iterable[dict[str, Any]]) -> int:
    path.parent.mkdir(parents=True, exist_ok=True)
    count = 0
    with path.open("w", encoding="utf-8") as handle:
        for row in rows:
            handle.write(json.dumps(row, sort_keys=True) + "\n")
            count += 1
    return count


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--database-url", required=True, help="the audit log's Postgres URL")
    parser.add_argument("--out", default="training/labels.jsonl", help="where to write the pairs")
    args = parser.parse_args(argv)

    decisions, events = load(args.database_url)
    sides, unreadable = sides_from_events(events)
    rows, stats = examples(decisions, sides)
    written = write_jsonl(Path(args.out), rows)

    print(f"{len(decisions)} decisions, {len(events)} audit-log rows, {len(sides)} credentials read")
    print(f"wrote {written} labelled pairs to {args.out} ({len(FEATURE_NAMES)} features each)")
    print(
        f"confirmed {stats['confirmed']}, rejected {stats['rejected']}, "
        f"skipped {stats['skipped_missing_credential']} with a credential missing from the log"
    )
    if unreadable:
        print(f"{unreadable} rows carried a credential the graph engine would reject and were not read")
    if written == 0:
        print("nothing to export yet: answer a suggestion in the dashboard first")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
