"""The weighted-Jaccard link score from the v1 design.

Kept for two reasons: it needs no model file, so the service still answers when
none ships, and it is the benchmark a trained model has to beat.
"""

from __future__ import annotations

from app.features import NAME_MATCH, Side, canonical, features

# Attribute weights from docs/implementation_plan.txt 6.1: an email is a far
# better sign of one person than a shared name.
WEIGHTS: dict[str, float] = {"email": 0.9, "phone": 0.8, "address": 0.5, "dob": 0.4, "name": 0.3}

# A match is worth 1; name and address get partial credit because they are
# spelled differently from one document to the next.
_PARTIAL = {"address": 0.5}


def score(left: Side, right: Side, values: dict[str, float] | None = None) -> tuple[float, dict[str, float]]:
    """Return the score and each family's share of it.

    The v1 formula is sum(weight * match) / sum(weight). The denominator is the
    weight of the families both credentials actually carry: two credentials with
    only an email in common would otherwise never pass a 0.6 threshold however
    well that email matches.
    """
    # values lets the caller extract the features once and reuse them.
    got = values if values is not None else features(left, right)
    matches = {
        "email": got["email_match"],
        "phone": got["phone_match"],
        "address": got["address_similarity"] if got["address_similarity"] >= _PARTIAL["address"] else 0.0,
        "dob": got["dob_match"],
        "name": got["name_similarity"] if got["name_similarity"] >= NAME_MATCH else 0.0,
    }
    comparable = [family for family in WEIGHTS if _present(family, left, right)]
    total = sum(WEIGHTS[family] for family in comparable)
    if total == 0:
        return 0.0, {}
    shares = {family: WEIGHTS[family] * matches[family] / total for family in comparable}
    return min(1.0, sum(shares.values())), shares


def _present(family: str, left: Side, right: Side) -> bool:
    """Whether both sides carry a value in this family, i.e. whether it can be compared."""
    left_attrs, right_attrs = left.attributes, right.attributes
    if family == "name":
        return _has_any(left_attrs, _NAME) and _has_any(right_attrs, _NAME)
    if family == "address":
        return _has_prefix(left_attrs) and _has_prefix(right_attrs)
    return _has_any(left_attrs, _FAMILY_ATTRIBUTES[family]) and _has_any(right_attrs, _FAMILY_ATTRIBUTES[family])


_NAME = ("name", "fullname", "givenname", "firstname", "familyname", "lastname", "surname")

_FAMILY_ATTRIBUTES = {
    "email": ("email", "emailaddress", "mail"),
    "phone": ("phone", "phonenumber", "telephone", "mobile", "mobilenumber", "cell"),
    "dob": ("dob", "dateofbirth", "birthdate", "birthday"),
}


def _has_any(attributes: dict[str, str], names: tuple[str, ...]) -> bool:
    return any(canonical(attribute) in names and str(value).strip() for attribute, value in attributes.items())


def _has_prefix(attributes: dict[str, str]) -> bool:
    return any(canonical(attribute).startswith(("address", "homeaddress", "residence")) for attribute in attributes)
