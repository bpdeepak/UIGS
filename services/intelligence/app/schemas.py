"""The HTTP contract graph-engine calls. Mirrored in api/openapi/intelligence.v1.yaml."""

from __future__ import annotations

from pydantic import BaseModel, Field, field_validator

# Bounds on one request. graph-engine already caps the number of pairs, but the
# service is the boundary: a signed caller that sends a huge attribute map must be
# refused here rather than buffered.
MAX_ATTRIBUTES = 200
MAX_ATTRIBUTE_NAME = 128
MAX_VALUE_CHARS = 4096


class Side(BaseModel):
    """One credential's view of a person: its claims plus where it came from."""

    attributes: dict[str, str] = Field(default_factory=dict, max_length=MAX_ATTRIBUTES)
    issuer: str = Field(default="", max_length=512)
    issuance_date: str = Field(default="", max_length=64)

    @field_validator("attributes")
    @classmethod
    def _bounded(cls, value: dict[str, str]) -> dict[str, str]:
        for name, text in value.items():
            if len(name) > MAX_ATTRIBUTE_NAME or len(text) > MAX_VALUE_CHARS:
                raise ValueError("an attribute name or value is longer than the service accepts")
        return value


class Pair(BaseModel):
    """Two credentials to compare, identified by the caller's own pair id."""

    pair_id: str
    left: Side
    right: Side


class ScoreRequest(BaseModel):
    pairs: list[Pair] = Field(default_factory=list)
    # threshold is optional: the service's configured default applies when it is absent.
    threshold: float | None = None


class Contribution(BaseModel):
    """How much one feature moved the score, as a share of the explanation."""

    feature: str
    value: float
    weight: float


class Score(BaseModel):
    pair_id: str
    score: float = Field(ge=0.0, le=1.0)
    above_threshold: bool
    contributions: list[Contribution] = Field(default_factory=list)


class ScoreResponse(BaseModel):
    model: str
    threshold: float
    scores: list[Score] = Field(default_factory=list)


class ConflictView(BaseModel):
    """One unresolved conflict, as the assistant needs to see it.

    The claim ids travel with the values: a proposal has to name a claim that exists,
    and the model cannot invent one it was never shown.
    """

    conflict_id: str
    attribute: str
    claim_a_id: str = ""
    claim_a_value: str
    claim_b_id: str = ""
    claim_b_value: str


class ClaimView(BaseModel):
    """One claim inside a credential, as the assistant reasons over it."""

    attribute: str = Field(default="", max_length=MAX_ATTRIBUTE_NAME)
    value: str = Field(default="", max_length=MAX_VALUE_CHARS)
    status: str = Field(default="", max_length=64)


class CredentialView(BaseModel):
    """One credential the user holds.

    Expired credentials are included on purpose. "Which of my credentials is out
    of date?" is a question about them, and a credential the assistant never sees
    cannot appear in its answer: leaving them out made every answer say the graph
    was fine. expired is the caller's own verdict on expiration_date, so the two
    never disagree.
    """

    id: str = Field(default="", max_length=128)
    issuer: str = Field(default="", max_length=512)
    type: str = Field(default="", max_length=256)
    expiration_date: str = Field(default="", max_length=64)
    expired: bool = False
    claims: list[ClaimView] = Field(default_factory=list, max_length=MAX_ATTRIBUTES)


class GraphContext(BaseModel):
    """The graph slice that travels with an assistant question.

    The assistant holds no database connection, so the caller sends what the
    question needs: pseudonymised attribute values, the conflicts and the
    credentials that support them.
    """

    attributes: dict[str, str] = Field(default_factory=dict)
    conflicts: list[ConflictView] = Field(default_factory=list)
    credentials: list[CredentialView] = Field(default_factory=list)

    @field_validator("credentials", mode="before")
    @classmethod
    def _accept_bare_ids(cls, value: object) -> object:
        """Tolerate the older shape, a list of credential ids.

        graph-engine and this service deploy separately, so a request built by the
        previous release must still parse: it simply carries no credential detail.
        """
        if isinstance(value, list):
            return [{"id": item} if isinstance(item, str) else item for item in value]
        return value


class AskRequest(BaseModel):
    question: str = Field(min_length=1, max_length=500)
    context: GraphContext
    # reveal_private is the dashboard's "show private details" switch. It is off by
    # default, so a caller that does not send it can only ever get masked values.
    reveal_private: bool = False


class Proposal(BaseModel):
    """A change the user may make. The assistant never applies it itself."""

    kind: str
    conflict_id: str = ""
    preferred_claim_id: str = ""
    note: str = ""


class AskResponse(BaseModel):
    answer: str
    provider: str
    proposals: list[Proposal] = Field(default_factory=list)
