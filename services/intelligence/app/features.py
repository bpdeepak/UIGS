"""Turns two credentials into the numbers a link scorer reads.

Every feature is in [0, 1] and higher means "more likely the same person", so
the model, the weighted-Jaccard baseline and a person reading the explanation
bars all point the same way.

The input is the flattened claims the graph engine already stores
(`attribute -> value`, e.g. `address.street -> 4th Cross`), not the raw VC, so
this module never needs to know how a credential was shaped.
"""

from __future__ import annotations

import re
import unicodedata
from dataclasses import dataclass
from datetime import date, datetime

# FEATURE_NAMES is the model's input order. A trained model carries its own
# feature names, and a mismatch is refused at load time rather than scored wrongly.
FEATURE_NAMES: tuple[str, ...] = (
    "email_match",
    "phone_match",
    "name_similarity",
    "address_similarity",
    "dob_match",
    "shared_issuer",
    "issued_together",
    "attribute_overlap",
)

# How far apart two credentials may be issued before "same period" stops counting.
ISSUE_WINDOW_DAYS = 730.0

# A spelling variant still counts as the same name for the baseline.
NAME_MATCH = 0.92

_EMAIL_ATTRIBUTES = {"email", "emailaddress", "mail"}
_PHONE_ATTRIBUTES = {"phone", "phonenumber", "telephone", "mobile", "mobilenumber", "cell"}
_NAME_ATTRIBUTES = {"name", "fullname", "displayname", "givenname", "firstname", "middlename", "familyname", "lastname", "surname"}
_DOB_ATTRIBUTES = {"dob", "dateofbirth", "birthdate", "birthday"}
_ADDRESS_PREFIXES = ("address", "homeaddress", "residence", "postaladdress")

_DATE_LAYOUTS = ("%Y-%m-%d", "%Y/%m/%d", "%d-%m-%Y", "%Y-%m-%dT%H:%M:%SZ", "%Y-%m-%dT%H:%M:%S%z", "%B %d, %Y", "%b %d, %Y", "%d %B %Y")
_TOKEN = re.compile(r"[a-z0-9]+")


@dataclass(frozen=True)
class Side:
    """One credential, ready to compare."""

    attributes: dict[str, str]
    issuer: str = ""
    issuance_date: str = ""


def canonical(attribute: str) -> str:
    """Fold the spelling variants of one attribute (given_name, givenName) together."""
    return re.sub(r"[\s_\-]", "", attribute.strip().lower())


def normalize_text(value: str) -> str:
    """Lowercase, strip accents and collapse whitespace so cosmetics never decide a match."""
    folded = unicodedata.normalize("NFKD", value)
    ascii_only = "".join(ch for ch in folded if not unicodedata.combining(ch))
    return " ".join(ascii_only.lower().split())


def parse_date(value: str) -> date | None:
    """Parse the date formats credentials use in practice, or return None."""
    text = value.strip()
    for layout in _DATE_LAYOUTS:
        try:
            return datetime.strptime(text, layout).date()
        except ValueError:
            continue
    return None


def jaro(a: str, b: str) -> float:
    """Jaro similarity of two strings, in [0, 1]."""
    if a == b:
        return 1.0
    if not a or not b:
        return 0.0
    window = max(len(a), len(b)) // 2 - 1
    a_matched = [False] * len(a)
    b_matched = [False] * len(b)
    matches = 0
    for i, ch in enumerate(a):
        for j in range(max(0, i - window), min(len(b), i + window + 1)):
            if not b_matched[j] and b[j] == ch:
                a_matched[i] = b_matched[j] = True
                matches += 1
                break
    if matches == 0:
        return 0.0
    transpositions = 0
    k = 0
    for i, matched in enumerate(a_matched):
        if not matched:
            continue
        while not b_matched[k]:
            k += 1
        if a[i] != b[k]:
            transpositions += 1
        k += 1
    transpositions //= 2
    return (matches / len(a) + matches / len(b) + (matches - transpositions) / matches) / 3.0


def jaro_winkler(a: str, b: str, prefix_scale: float = 0.1, max_prefix: int = 4) -> float:
    """Jaro with the shared-prefix boost that makes "Deepak" and "Deepak B P" close."""
    base = jaro(a, b)
    prefix = 0
    for left, right in zip(a, b):
        if left != right or prefix == max_prefix:
            break
        prefix += 1
    return min(1.0, base + prefix * prefix_scale * (1.0 - base))


def features(left: Side, right: Side) -> dict[str, float]:
    """Extract every feature for one pair of credentials."""
    a, b = _extract(left), _extract(right)
    name = 0.0
    if a["name"] and b["name"]:
        name = jaro_winkler(a["name"], b["name"])
    return {
        "email_match": _flag(a["emails"] & b["emails"]),
        "phone_match": _flag(_phones_overlap(a["phones"], b["phones"])),
        "name_similarity": name,
        "address_similarity": _jaccard(a["address_tokens"], b["address_tokens"]),
        "dob_match": _flag(a["dob"] is not None and a["dob"] == b["dob"]),
        "shared_issuer": _flag(bool(a["issuer"]) and a["issuer"] == b["issuer"]),
        "issued_together": _issued_together(a["issued"], b["issued"]),
        "attribute_overlap": _jaccard(a["pairs"], b["pairs"]),
    }


def vector(left: Side, right: Side) -> list[float]:
    """The feature values in FEATURE_NAMES order, ready for the model."""
    return vector_from(features(left, right))


def vector_from(got: dict[str, float]) -> list[float]:
    """The same order from features already extracted, so a caller can reuse them."""
    return [got[name] for name in FEATURE_NAMES]


def _extract(side: Side) -> dict:
    emails: set[str] = set()
    phones: list[str] = []
    names: dict[str, str] = {}
    address_tokens: set[str] = set()
    dob: date | None = None
    pairs: set[tuple[str, str]] = set()

    for attribute, raw in side.attributes.items():
        value = str(raw).strip()
        if not value:
            continue
        attr = canonical(attribute)
        if attr in _EMAIL_ATTRIBUTES:
            emails.add(normalize_text(value))
        elif attr in _PHONE_ATTRIBUTES:
            digits = re.sub(r"\D", "", value)
            if digits:
                phones.append(digits)
        elif attr in _NAME_ATTRIBUTES:
            names[attr] = normalize_text(value)
        elif attr in _DOB_ATTRIBUTES:
            dob = dob or parse_date(value)
        if attr.startswith(_ADDRESS_PREFIXES):
            address_tokens.update(_TOKEN.findall(normalize_text(value)))
        pairs.add((attr, normalize_text(value)))

    return {
        "emails": emails,
        "phones": phones,
        # given name before family name reads like a person's name; dict order is
        # attribute order, so sorting the keys keeps it stable across runs.
        "name": " ".join(names[key] for key in sorted(names)),
        "address_tokens": address_tokens,
        "dob": dob,
        "issuer": normalize_text(side.issuer),
        "issued": parse_date(side.issuance_date) or _parse_datetime(side.issuance_date),
        "pairs": pairs,
    }


def _parse_datetime(value: str) -> date | None:
    """Issuance dates are usually RFC 3339, which parse_date covers; be forgiving anyway."""
    try:
        return datetime.fromisoformat(value.strip().replace("Z", "+00:00")).date()
    except ValueError:
        return None


def _phones_overlap(left: list[str], right: list[str]) -> bool:
    """Compare the last ten digits, so +91 94800 63513 matches 9480063513."""
    tails = {phone[-10:] for phone in left if len(phone) >= 10}
    return any(phone[-10:] in tails for phone in right if len(phone) >= 10)


def _issued_together(left: date | None, right: date | None) -> float:
    if left is None or right is None:
        return 0.0
    gap = abs((left - right).days)
    return max(0.0, 1.0 - gap / ISSUE_WINDOW_DAYS)


def _jaccard(left: set, right: set) -> float:
    if not left or not right:
        return 0.0
    union = left | right
    return len(left & right) / len(union)


def _flag(value: bool) -> float:
    return 1.0 if value else 0.0
