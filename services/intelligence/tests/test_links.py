"""The link service: thresholds, ordering and the pair cap."""

from __future__ import annotations

from app.links import LinkService
from app.model import LinkModel
from app.schemas import Pair, Side


def service(threshold: float = 0.6, max_pairs: int = 200) -> LinkService:
    return LinkService(LinkModel(""), threshold, max_pairs)


def pair(pair_id: str, left: Side, right: Side) -> Pair:
    return Pair(pair_id=pair_id, left=left, right=right)


def test_matching_pairs_clear_the_threshold():
    same = Side(attributes={"email": "a@example.com"})
    other = Side(attributes={"email": "b@example.com"})
    scores = service().score([pair("p1", same, same), pair("p2", same, other)])
    assert [s.pair_id for s in scores] == ["p1", "p2"]
    assert scores[0].above_threshold is True
    assert scores[1].above_threshold is False


def test_the_caller_can_lower_the_threshold():
    left = Side(attributes={"name": "Deepak B P"})
    right = Side(attributes={"name": "Deepak BP"})
    # Scores about 0.98: under the service default of 0.99, over the caller's 0.5.
    assert service(0.99).score([pair("p1", left, right)])[0].above_threshold is False
    assert service(0.99).score([pair("p1", left, right)], threshold=0.5)[0].above_threshold is True


def test_pairs_beyond_the_cap_are_dropped_not_refused():
    sides = [
        pair(f"p{i}", Side(attributes={"email": f"{i}@example.com"}), Side(attributes={"email": f"{i}@example.com"}))
        for i in range(5)
    ]
    scores = service(max_pairs=2).score(sides)
    assert [s.pair_id for s in scores] == ["p0", "p1"]
