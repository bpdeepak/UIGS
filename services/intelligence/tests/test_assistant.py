"""The assistant's loop: tools, proposals, fallback and no writes."""

from __future__ import annotations

import asyncio
import json

import pytest

from app.assistant import Assistant, ProviderError
from app.schemas import ConflictView, GraphContext


class ScriptedProvider:
    name = "scripted"

    def __init__(self, replies: list[str]) -> None:
        self.replies = replies
        self.calls = 0

    async def complete(self, system: str, messages: list[dict[str, str]]) -> str:
        reply = self.replies[min(self.calls, len(self.replies) - 1)]
        self.calls += 1
        return reply


class BrokenProvider:
    name = "broken"

    async def complete(self, system: str, messages: list[dict[str, str]]) -> str:
        raise ProviderError("quota")


CONTEXT = GraphContext(
    attributes={"email": "deepak@example.com", "name": "B P Deepak"},
    conflicts=[
        ConflictView(
            conflict_id="c1",
            attribute="dateOfBirth",
            claim_a_id="claim-26",
            claim_a_value="2004-12-26",
            claim_b_id="claim-25",
            claim_b_value="2004-12-25",
        )
    ],
    credentials=["cred-1", "cred-2"],
)


def ask(assistant: Assistant, question: str = "which date of birth is right?"):
    return asyncio.run(assistant.ask(question, CONTEXT))


def test_a_tool_call_is_answered_from_the_context():
    provider = ScriptedProvider(
        [
            json.dumps({"tool": "lookup_attribute", "argument": "email"}),
            json.dumps({"answer": "One credential states <EMAIL_1>."}),
        ]
    )
    answer = ask(Assistant(providers=[provider]))
    assert provider.calls == 2
    assert answer.answer == "One credential states deepak@example.com."
    assert answer.proposals == []


def test_proposals_are_returned_but_never_applied():
    provider = ScriptedProvider(
        [
            json.dumps(
                {
                    "answer": "Keep the newer one.",
                    "proposals": [{"kind": "resolve_conflict", "conflict_id": "c1", "preferred_claim_id": "claim-26"}],
                }
            )
        ]
    )
    answer = ask(Assistant(providers=[provider]))
    assert [p.kind for p in answer.proposals] == ["resolve_conflict"]
    assert answer.proposals[0].preferred_claim_id == "claim-26"


def test_an_unknown_proposal_is_dropped():
    provider = ScriptedProvider([json.dumps({"answer": "ok", "proposals": [{"kind": "delete_everything"}]})])
    assert ask(Assistant(providers=[provider])).proposals == []


def test_prose_instead_of_json_is_still_an_answer():
    provider = ScriptedProvider(["Your email appears in two credentials."])
    assert ask(Assistant(providers=[provider])).answer == "Your email appears in two credentials."


def test_the_fallback_provider_answers_when_the_first_fails():
    fallback = ScriptedProvider([json.dumps({"answer": "second provider here"})])
    answer = ask(Assistant(providers=[BrokenProvider(), fallback]))
    assert answer.provider == "scripted"


def test_the_tool_loop_is_bounded():
    provider = ScriptedProvider([json.dumps({"tool": "list_credentials", "argument": ""})])
    answer = ask(Assistant(providers=[provider]))
    assert provider.calls == 3
    assert "could not finish" in answer.answer


def test_no_provider_raises():
    with pytest.raises(ProviderError):
        ask(Assistant(providers=[]))

def test_a_huge_context_is_truncated_before_it_reaches_a_model():
    from app.assistant import MAX_CONTEXT_CHARS, _render_context
    from app.pseudonymize import Pseudonymizer

    big = GraphContext(
        attributes={f"attribute_{i}": "v" * 200 for i in range(100)},
        conflicts=[
            ConflictView(conflict_id=f"c{i}", attribute="name", claim_a_value="a" * 200, claim_b_value="b" * 200)
            for i in range(20)
        ],
    )
    text = _render_context(big, Pseudonymizer())
    # Pseudonymisation keeps values short; the cap is the backstop for a large graph.
    assert len(text) <= MAX_CONTEXT_CHARS + len("\n(context truncated)")

def test_a_proposal_naming_a_claim_outside_the_context_is_dropped():
    # The mutation would reject this id, so offering it would only waste a click.
    provider = ScriptedProvider(
        [
            json.dumps(
                {
                    "answer": "Keep the 26th.",
                    "proposals": [{"kind": "resolve_conflict", "conflict_id": "c1", "preferred_claim_id": "invented"}],
                }
            )
        ]
    )
    assert ask(Assistant(providers=[provider])).proposals == []


def test_a_proposal_for_an_unknown_conflict_is_dropped():
    provider = ScriptedProvider(
        [
            json.dumps(
                {
                    "answer": "ok",
                    "proposals": [{"kind": "resolve_conflict", "conflict_id": "nope", "preferred_claim_id": "claim-26"}],
                }
            )
        ]
    )
    assert ask(Assistant(providers=[provider])).proposals == []


def test_a_fenced_reply_is_read():
    provider = ScriptedProvider(['```json\n{"answer": "Two credentials state <EMAIL_1>."}\n```'])
    assert ask(Assistant(providers=[provider])).answer == "Two credentials state deepak@example.com."


def test_a_truncated_reply_is_repaired_once():
    provider = ScriptedProvider(['{"answer": "cut off mid', '{"answer": "repaired answer"}'])
    answer = ask(Assistant(providers=[provider]))
    assert answer.answer == "repaired answer"
    assert provider.calls == 2


def test_a_reply_that_never_parses_is_a_clear_failure():
    provider = ScriptedProvider(['{"answer": "still cut off'])
    with pytest.raises(ProviderError) as raised:
        ask(Assistant(providers=[provider]))
    assert raised.value.kind == "empty"


def test_raw_json_is_never_returned_as_the_answer():
    provider = ScriptedProvider(['{"answer": "unterminated'])
    with pytest.raises(ProviderError):
        ask(Assistant(providers=[provider]))


def test_an_empty_answer_is_a_clear_failure():
    provider = ScriptedProvider([json.dumps({"answer": "  ", "proposals": []})])
    with pytest.raises(ProviderError) as raised:
        ask(Assistant(providers=[provider]))
    assert raised.value.kind == "empty"
