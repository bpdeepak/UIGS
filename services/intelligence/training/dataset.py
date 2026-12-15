"""Synthetic matched/unmatched credential pairs for training the link scorer.

There is no labelled data yet: a new graph has only the sample credentials, and
user confirmations arrive slowly. So the model is trained on pairs generated from
a synthetic population and is later retrained on real labels (the confirm/reject
decisions the graph engine records).

The generator is deliberately adversarial. A pair that shares only a surname and
a city must look different from a pair that shares an email, and homonyms (same
full name, different date of birth) must be labelled as different people.
"""

from __future__ import annotations

import random
from dataclasses import dataclass

from app.features import Side

GIVEN_NAMES = (
    "Deepak", "Ananya", "Rahul", "Priya", "Arjun", "Meera", "Vikram", "Sneha", "Karthik", "Divya",
    "Rohan", "Ishita", "Aditya", "Nisha", "Sanjay", "Kavya", "Manoj", "Pooja", "Suresh", "Lakshmi",
    "Farhan", "Aisha", "Joseph", "Grace", "Wei", "Lin", "Mateo", "Sofia", "Noah", "Emma",
)
FAMILY_NAMES = (
    "Deepak", "Sharma", "Iyer", "Nair", "Reddy", "Menon", "Patel", "Rao", "Kulkarni", "Bose",
    "Gupta", "Chopra", "Khan", "Fernandes", "Thomas", "Zhang", "Silva", "Kumar", "Verma", "Pillai",
)
CITIES = ("Bengaluru", "Mumbai", "Pune", "Hyderabad", "Chennai", "Delhi", "Kochi", "Mysuru")
STREETS = ("4th Cross", "MG Road", "Jayanagar 3rd Block", "Sector 12", "Church Street", "Ring Road")
ISSUERS = (
    "did:web:ramaiah.example", "did:web:employer.example", "https://accounts.example.gov",
    "did:web:bank.example", "did:web:university.example", "did:key:z6MkExampleIssuer",
)

# NAME_VARIANTS is how often a document keeps only an initial for the given name.
NAME_VARIANTS = 0.35


@dataclass(frozen=True)
class Person:
    """One synthetic identity, from which several credential views can be made."""

    person_id: int
    given: str
    family: str
    email: str
    phone: str
    dob: str
    street: str
    city: str
    postal: str


def make_person(rng: random.Random, person_id: int) -> Person:
    given = rng.choice(GIVEN_NAMES)
    family = rng.choice(FAMILY_NAMES)
    handle = f"{given.lower()}.{family.lower()}{rng.randint(1, 99)}"
    return Person(
        person_id=person_id,
        given=given,
        family=family,
        email=f"{handle}@{rng.choice(('example.com', 'mail.example', 'work.example'))}",
        phone=f"+91{rng.randint(6000000000, 9999999999)}",
        dob=f"{rng.randint(1970, 2004)}-{rng.randint(1, 12):02d}-{rng.randint(1, 28):02d}",
        street=f"{rng.randint(1, 120)} {rng.choice(STREETS)}",
        city=rng.choice(CITIES),
        postal=f"{rng.randint(560001, 560103)}",
    )


def credential_view(rng: random.Random, person: Person) -> Side:
    """One document about a person: a subset of their facts, in a document's spelling."""
    attributes: dict[str, str] = {}
    if rng.random() < 0.9:
        name = f"{person.given} {person.family}"
        if rng.random() < NAME_VARIANTS:
            name = rng.choice((f"{person.given[0]} {person.family}", f"{person.given} {person.family[0]}.", person.family))
        if rng.random() < 0.3:
            # Some documents keep the parts apart instead of one full name.
            attributes["givenName"] = person.given
            attributes["familyName"] = person.family
        else:
            attributes["name"] = name
    if rng.random() < 0.6:
        email = person.email
        if rng.random() < 0.2:
            email = email.upper() if rng.random() < 0.5 else f" {email} "
        attributes["email"] = email
    if rng.random() < 0.45:
        phone = person.phone
        if rng.random() < 0.3:
            phone = phone.replace("+91", "")
        attributes["phone"] = phone
    if rng.random() < 0.5:
        attributes["dateOfBirth"] = person.dob if rng.random() < 0.8 else person.dob.replace("-", "/")
    if rng.random() < 0.45:
        attributes["address.street"] = person.street
        attributes["address.city"] = person.city
        if rng.random() < 0.5:
            attributes["address.postalCode"] = person.postal
    if not attributes:
        attributes["name"] = f"{person.given} {person.family}"
    year = rng.randint(2018, 2025)
    return Side(
        attributes=attributes,
        issuer=rng.choice(ISSUERS),
        issuance_date=f"{year}-{rng.randint(1, 12):02d}-{rng.randint(1, 28):02d}",
    )


def build_pairs(count: int, seed: int, first_person_id: int = 0) -> list[tuple[Side, Side, int]]:
    """Return count labelled pairs: (left, right, 1 for same person, 0 for different).

    Half the pairs are matches. The other half are hard negatives, because random
    negatives teach a model nothing: 40% share a surname and a city, 20% are
    homonyms (same full name, different everything else).
    """
    rng = random.Random(seed)
    people = [make_person(rng, first_person_id + i) for i in range(max(4, count))]
    pairs: list[tuple[Side, Side, int]] = []
    for index in range(count):
        if index % 2 == 0:
            person = people[rng.randrange(len(people))]
            pairs.append((credential_view(rng, person), credential_view(rng, person), 1))
            continue
        left_person = people[rng.randrange(len(people))]
        roll = rng.random()
        if roll < 0.4:
            # Same surname and city: an in-law, a flatmate, a namesake in the same town.
            same = [
                p for p in people
                if p.family == left_person.family and p.city == left_person.city and p.person_id != left_person.person_id
            ]
            right_person = rng.choice(same) if same else people[rng.randrange(len(people))]
        elif roll < 0.6:
            # Homonym: same full name, different date of birth and contact details.
            same = [
                p for p in people
                if p.given == left_person.given and p.family == left_person.family and p.person_id != left_person.person_id
            ]
            right_person = rng.choice(same) if same else people[rng.randrange(len(people))]
        else:
            right_person = people[rng.randrange(len(people))]
        if right_person.person_id == left_person.person_id:
            right_person = people[(people.index(left_person) + 1) % len(people)]
        pairs.append((credential_view(rng, left_person), credential_view(rng, right_person), 0))
    return pairs
