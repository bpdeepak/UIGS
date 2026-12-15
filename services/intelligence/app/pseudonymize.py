"""Hides claim values from the model without hiding the shape of the graph.

The assistant needs to reason about "this email appears in two credentials", not
about whose email it is. Values are replaced by stable placeholders
(`<EMAIL_1>`, `<ADDRESS_2>`), the mapping stays in this process, and the answer
is put back together here. Nothing about the mapping is logged.
"""

from __future__ import annotations

import re

from app.features import canonical

# MASK is what the dashboard shows instead of a private value (src/lib/identity.ts).
# The same dots are used here, so an answer and the card beside it agree.
MASK = "••••••"

# _PRIVATE mirrors the dashboard's list: facts that identify or locate a person.
_PRIVATE = {
    "dateofbirth", "birthdate", "dob", "placeofbirth", "birthplace",
    "documentnumber", "idnumber", "passportnumber", "nationalid", "nationalidnumber", "ssn",
    "socialsecuritynumber", "taxid", "licensenumber", "employeeid", "studentid", "memberid",
    "address", "streetaddress", "homeaddress", "postalcode", "zipcode", "phone", "phonenumber",
    "telephone", "mobile",
}


def is_private(attribute: str) -> bool:
    """Whether the dashboard hides this attribute until the user asks to see it."""
    return any(part in _PRIVATE for part in re.split(r"[.\s_-]+", str(attribute).lower()) if part)

_EMAIL = {"email", "emailaddress", "mail"}
_PHONE = {"phone", "phonenumber", "telephone", "mobile", "mobilenumber", "cell"}
_NAME = {"name", "fullname", "displayname", "givenname", "firstname", "middlename", "familyname", "lastname", "surname"}
_DOB = {"dob", "dateofbirth", "birthdate", "birthday"}


def label_for(attribute: str) -> str:
    """The kind of value an attribute carries, as it appears in a placeholder."""
    attr = canonical(attribute)
    if attr in _EMAIL:
        return "EMAIL"
    if attr in _PHONE:
        return "PHONE"
    if attr in _NAME:
        return "NAME"
    if attr in _DOB:
        return "DOB"
    if attr.startswith(("address", "homeaddress", "residence")):
        return "ADDRESS"
    return "VALUE"


class Pseudonymizer:
    """Replaces values with placeholders, keeping one placeholder per distinct value."""

    def __init__(self, reveal_private: bool = False) -> None:
        self._forward: dict[str, str] = {}
        self._back: dict[str, str] = {}
        self._counts: dict[str, int] = {}
        # Placeholders standing for a value the dashboard would hide. They are
        # restored as dots unless the user turned private details on.
        self._private: set[str] = set()
        self._reveal = reveal_private

    def hide(self, attribute: str, value: str) -> str:
        """Return the placeholder for value, creating one the first time it is seen."""
        if not value.strip():
            return value
        if value in self._forward:
            return self._forward[value]
        kind = label_for(attribute)
        self._counts[kind] = self._counts.get(kind, 0) + 1
        placeholder = f"<{kind}_{self._counts[kind]}>"
        self._forward[value] = placeholder
        self._back[placeholder] = value
        if is_private(attribute):
            self._private.add(placeholder)
        return placeholder

    def hide_known(self, text: str) -> str:
        """Replace values this request already hid, without inventing placeholders.

        This is for text the user typed. Hiding a whole question would replace the
        entire sentence with one placeholder and leave the model with no question at
        all, which is what made every question come back as "your credentials do not
        state that". Only values already in the graph slice are substituted, and
        longest first so one value that contains another does not win.
        """
        for value, placeholder in sorted(self._forward.items(), key=lambda item: -len(item[0])):
            if value.strip():
                text = text.replace(value, placeholder)
        return text

    def hide_attributes(self, attributes: dict[str, str]) -> dict[str, str]:
        """Hide every value of an attribute map."""
        return {attribute: self.hide(attribute, str(value)) for attribute, value in attributes.items()}

    def restore(self, text: str) -> str:
        """Put real values back into an answer that quotes placeholders.

        A value the dashboard hides comes back as dots unless the user asked to
        see private details, so an answer can never print what the screen masks.
        """
        for placeholder, value in self._back.items():
            shown = value if self._reveal or placeholder not in self._private else MASK
            text = text.replace(placeholder, shown)
        return text

    def masks(self, placeholder: str) -> bool:
        """Whether this placeholder stands for a value the dashboard hides."""
        return placeholder in self._private

    def mapping(self) -> dict[str, str]:
        """Placeholder to value. Only for tests; never log or send this."""
        return dict(self._back)

    def private_placeholders(self) -> set[str]:
        """The placeholders whose value is hidden by default. Only for tests."""
        return set(self._private)
