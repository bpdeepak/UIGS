"""A suggestion needs two independent signals, not just a high score.

The prevalence measurement in `training/evaluate.py` showed where a score alone is
not enough: on thin documents, at the 5% base rate a real candidate set has, the
shipped threshold was right about half the time. The fix is a rule rather than a
tuned number.

A signal is one fact the two documents agree on. Signals are grouped into families,
and one family counts once however many attributes it covers, because the same fact
written twice is not corroboration:

- `name`: the name similarity says the two names are the same person's name. A full
  name, a `givenName`/`familyName` pair and an initial-and-surname variant are all
  this one family.
- `contact`: an email match or a phone match. Both are one family: they are how to
  reach someone, and a document that carries both is one record of that, so it is
  exactly the case where a single wrong link would otherwise count twice.
- `birth`: the date of birth matches.
- `address`: the address token overlap says the two addresses are the same place.

Deliberately not signals: `shared_issuer`, `issued_together` and `attribute_overlap`.
Provenance says where a document came from, not who it is about: two documents from
the same issuer, or issued the same week, tell you nothing about identity, and
`attribute_overlap` is a summary of the other features, so counting it would be
counting the same fact again.

A pair is suggested only when at least two different families agree and the score
clears the threshold. Pairs that fail the rule are held back, not shown with a low
score: a suggestion the user has to reject is worse than no suggestion.
"""

from __future__ import annotations

# NAME_AGREES and ADDRESS_AGREES are where a fuzzy signal counts as agreement. They
# are structural, not tuned: 0.85 Jaro-Winkler is a near-identical spelling, and 0.6
# address overlap is most of the address tokens in common.
NAME_AGREES = 0.85
ADDRESS_AGREES = 0.6

# SIGNAL_FAMILIES is the set a pair has to draw two different members from.
SIGNAL_FAMILIES: tuple[str, ...] = ("name", "contact", "birth", "address")

# MIN_SIGNALS is how many independent families must agree.
MIN_SIGNALS = 2


def agreeing_signals(values: dict[str, float]) -> set[str]:
    """Return the families that agree for one pair, given its extracted features."""
    signals: set[str] = set()
    if values.get("name_similarity", 0.0) >= NAME_AGREES:
        signals.add("name")
    if values.get("email_match", 0.0) >= 1.0 or values.get("phone_match", 0.0) >= 1.0:
        signals.add("contact")
    if values.get("dob_match", 0.0) >= 1.0:
        signals.add("birth")
    if values.get("address_similarity", 0.0) >= ADDRESS_AGREES:
        signals.add("address")
    return signals


def corroborated(values: dict[str, float]) -> bool:
    """True when at least two independent families agree."""
    return len(agreeing_signals(values)) >= MIN_SIGNALS
