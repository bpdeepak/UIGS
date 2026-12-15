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
class Shape:
    """How much a set of documents carries, and how noisy the spellings are.

    A real candidate set is not one shape: a bank statement and a university record
    overlap in email, a scanned licence carries almost nothing but a name. Scoring
    one shape only would hide the cases the service actually gets.
    """

    name: str
    p_name: float = 0.9
    p_email: float = 0.6
    p_phone: float = 0.45
    p_dob: float = 0.5
    p_address: float = 0.45
    name_variant: float = NAME_VARIANTS
    noise: float = 0.2


DEFAULT_SHAPE = Shape(name="default")

# The shapes the prevalence report measures. sparse is a graph of thin documents,
# dense is a graph where almost everything is present, noisy is dense with the
# spelling drift real documents have.
SHAPES = (
    Shape(name="sparse", p_name=0.85, p_email=0.25, p_phone=0.15, p_dob=0.2, p_address=0.15, noise=0.2),
    Shape(name="dense", p_name=0.98, p_email=0.9, p_phone=0.8, p_dob=0.85, p_address=0.8, noise=0.1),
    Shape(name="noisy", p_name=0.95, p_email=0.85, p_phone=0.7, p_dob=0.8, p_address=0.7, name_variant=0.8, noise=0.6),
)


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


def credential_view(rng: random.Random, person: Person, shape: Shape = DEFAULT_SHAPE) -> Side:
    """One document about a person: a subset of their facts, in a document's spelling."""
    attributes: dict[str, str] = {}
    if rng.random() < shape.p_name:
        name = f"{person.given} {person.family}"
        if rng.random() < shape.name_variant:
            name = rng.choice((f"{person.given[0]} {person.family}", f"{person.given} {person.family[0]}.", person.family))
        if rng.random() < 0.3:
            # Some documents keep the parts apart instead of one full name.
            attributes["givenName"] = person.given
            attributes["familyName"] = person.family
        else:
            attributes["name"] = name
    if rng.random() < shape.p_email:
        email = person.email
        if rng.random() < shape.noise:
            email = email.upper() if rng.random() < 0.5 else f" {email} "
        attributes["email"] = email
    if rng.random() < shape.p_phone:
        phone = person.phone
        if rng.random() < shape.noise * 1.5:
            phone = phone.replace("+91", "")
        attributes["phone"] = phone
    if rng.random() < shape.p_dob:
        attributes["dateOfBirth"] = person.dob if rng.random() < 1 - shape.noise else person.dob.replace("-", "/")
    if rng.random() < shape.p_address:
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


def build_pairs(
    count: int, seed: int, first_person_id: int = 0, shape: Shape = DEFAULT_SHAPE
) -> list[tuple[Side, Side, int]]:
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
            pairs.append((credential_view(rng, person, shape), credential_view(rng, person, shape), 1))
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
        pairs.append((credential_view(rng, left_person, shape), credential_view(rng, right_person, shape), 0))
    return pairs


def build_candidate_sets(
    count: int,
    seed: int,
    first_person_id: int = 0,
    shape: Shape = DEFAULT_SHAPE,
    set_size: int = 20,
    match_rate: float = 0.05,
) -> list[list[tuple[Side, Side, int]]]:
    """Return candidate sets shaped like a real "is this me?" screen.

    Each set is one query document and set_size candidate documents, of which
    match_rate are the same person. Real candidate sets are mostly different people
    with one or two true matches in them, which is the base rate the scorer meets in
    production and the one an even split of pairs cannot measure.
    """
    rng = random.Random(seed)
    population = [make_person(rng, first_person_id + i) for i in range(max(50, count * 4))]
    matches = max(1, round(set_size * match_rate))
    sets: list[list[tuple[Side, Side, int]]] = []
    for _ in range(count):
        target = rng.choice(population)
        query = credential_view(rng, target, shape)
        labelled: list[tuple[Side, int]] = [(credential_view(rng, target, shape), 1) for _ in range(matches)]
        decoys = [p for p in population if p.person_id != target.person_id]
        # The decoys a real graph has: a namesake, then neighbours sharing a surname
        # and a city. Those are what make precision at a low base rate hard.
        homonyms = [p for p in decoys if p.given == target.given and p.family == target.family]
        surnames = [p for p in decoys if p.family == target.family and p.city == target.city]
        chosen: list[Person] = []
        for pool, take in ((homonyms, 1), (surnames, 2)):
            rng.shuffle(pool)
            chosen.extend(p for p in pool[:take] if p not in chosen)
        taken = {p.person_id for p in chosen}
        rest = [p for p in decoys if p.person_id not in taken]
        rng.shuffle(rest)
        chosen.extend(rest[: max(0, set_size - matches - len(chosen))])
        labelled.extend((credential_view(rng, p, shape), 0) for p in chosen)
        rng.shuffle(labelled)
        sets.append([(query, doc, label) for doc, label in labelled])
    return sets
