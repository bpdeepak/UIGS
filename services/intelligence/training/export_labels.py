"""Turn the graph's own confirm/reject answers into labelled pairs for retraining.

Phase 4 trains the scorer on a synthetic population because a new graph has no
answers yet. The demo account and real users do produce answers: `confirmLink` and
`rejectLink` write a row to `link_decisions` (and a LINK event to the audit log), and
this script turns those rows into the same feature vectors the scorer sees in
production, with the user's answer as the label.

Run from services/intelligence, against the audit log:

    python -m training.export_labels --database-url "$POSTGRES_URL" --out training/labels.jsonl

Then retrain with the real labels added to the synthetic ones:

    python -m training.train --out model/links-v1.json --labels training/labels.jsonl

Two things it deliberately does not do. It does not decide how to weight real labels
against synthetic ones — that is `train.py`'s business, and with a handful of rows
the answer is "a little". And it does not invent labels: a decision whose credential
is missing from the audit log is counted and skipped, never guessed.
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

# Attribute names the feature extractor knows, so a credential subject's own spelling
# ("emailAddress", "date_of_birth", "DOB") lands on the same key.
_ALIASES = {
    "email": "email",
    "emailaddress": "email",
    "mail": "email",
    "phone": "phone",
    "phonenumber": "phone",
    "telephone": "phone",
    "mobile": "phone",
    "mobilenumber": "phone",
    "cell": "phone",
    "name": "name",
    "fullname": "name",
    "displayname": "name",
    "givenname": "givenName",
    "firstname": "givenName",
    "familyname": "familyName",
    "lastname": "familyName",
    "surname": "familyName",
    "dob": "dateOfBirth",
    "dateofbirth": "dateOfBirth",
    "birthdate": "dateOfBirth",
    "birthday": "dateOfBirth",
    "nationality": "nationality",
    "documentnumber": "documentNumber",
}


def credential_id(event_id: str) -> str:
    """The node id the graph engine gives the credential created by this event."""
    return str(uuid.uuid5(ID_SPACE, "credential\x00" + event_id))


def _key(attribute: str) -> str:
    return "".join(ch for ch in attribute.lower() if ch.isalnum())


def attributes_from_subject(subject: dict[str, Any]) -> dict[str, str]:
    """A credential's claims as the flat attribute map the feature extractor reads."""
    attributes: dict[str, str] = {}
    for attribute, value in subject.items():
        if attribute in {"id", "@context", "type"}:
            continue
        name = _ALIASES.get(_key(attribute), attribute)
        if isinstance(value, (str, int, float)):
            attributes[name] = str(value)
        elif isinstance(value, dict):
            # An address or a name is often an object; its leaves are the claim.
            for leaf, leaf_value in value.items():
                if isinstance(leaf_value, (str, int, float)):
                    attributes[f"{attribute}.{leaf}"] = str(leaf_value)
    return attributes


def side_from_payload(payload: dict[str, Any]) -> Side:
    """One audit-log row's credential as a Side, ready for the same vector() the API uses."""
    subject = payload.get("credentialSubject") or {}
    if isinstance(subject, list):
        subject = subject[0] if subject else {}
    return Side(
        attributes=attributes_from_subject(subject),
        issuer=str(payload.get("issuer") or ""),
        issuance_date=str(payload.get("issuanceDate") or ""),
    )


def sides_by_credential(events: Iterable[tuple[str, dict[str, Any]]]) -> dict[str, Side]:
    """event_id -> Side, keyed by the credential id a decision points at."""
    return {credential_id(str(event_id)): side_from_payload(payload) for event_id, payload in events}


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
EVENTS_SQL = "SELECT event_id, raw_payload FROM ingestion_events WHERE source_type IN ('VC', 'OIDC')"


def load(database_url: str) -> tuple[list[tuple[str, str, str, bool]], list[tuple[str, dict[str, Any]]]]:
    """Read both sides out of Postgres. psycopg is a development dependency only."""
    import psycopg  # noqa: PLC0415  (offline tooling; the service image does not ship it)

    with psycopg.connect(database_url) as conn, conn.cursor() as cur:
        cur.execute(DECISIONS_SQL)
        decisions = [(str(u), str(s), str(t), bool(c)) for u, s, t, c in cur.fetchall()]
        cur.execute(EVENTS_SQL)
        events = [(str(e), payload or {}) for e, payload in cur.fetchall()]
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
    sides = sides_by_credential(events)
    rows, stats = examples(decisions, sides)
    written = write_jsonl(Path(args.out), rows)

    print(f"{len(decisions)} decisions, {len(events)} credentials in the audit log")
    print(f"wrote {written} labelled pairs to {args.out} ({len(FEATURE_NAMES)} features each)")
    print(
        f"confirmed {stats['confirmed']}, rejected {stats['rejected']}, "
        f"skipped {stats['skipped_missing_credential']} with a credential missing from the log"
    )
    if written == 0:
        print("nothing to export yet: answer a suggestion in the dashboard first")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
