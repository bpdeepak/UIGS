"""The HTTP contract graph-engine calls. Mirrored in api/openapi/intelligence.v1.yaml."""

from __future__ import annotations

from pydantic import BaseModel, Field


class Side(BaseModel):
    """One credential's view of a person: its claims plus where it came from."""

    attributes: dict[str, str] = Field(default_factory=dict)
    issuer: str = ""
    issuance_date: str = ""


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
    """One unresolved conflict, as the assistant needs to see it."""

    conflict_id: str
    attribute: str
    claim_a_value: str
    claim_b_value: str


class GraphContext(BaseModel):
    """The graph slice that travels with an assistant question.

    The assistant holds no database connection, so the caller sends what the
    question needs: pseudonymised attribute values, the conflicts and the
    credentials that support them.
    """

    attributes: dict[str, str] = Field(default_factory=dict)
    conflicts: list[ConflictView] = Field(default_factory=list)
    credentials: list[str] = Field(default_factory=list)


class AskRequest(BaseModel):
    question: str = Field(min_length=1, max_length=500)
    context: GraphContext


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
