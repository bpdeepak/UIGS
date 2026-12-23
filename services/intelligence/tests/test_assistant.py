"""The assistant's loop: tools, proposals, fallback and no writes."""

from __future__ import annotations

import asyncio
import json

import pytest

from app.assistant import SYSTEM_PROMPT, Assistant, ProviderError, _Toolbox, _direct_answer, _render_context
from app.pseudonymize import Pseudonymizer
from app.schemas import ClaimView, ConflictView, CredentialView, GraphContext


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


class RecordingProvider:
    """Returns a scripted continuation and keeps what it was sent."""

    name = "recording"

    def __init__(self, replies: list[str]) -> None:
        self.replies = replies
        self.sent: list[list[dict[str, str]]] = []

    async def complete(self, system: str, messages: list[dict[str, str]]) -> str:
        self.sent.append([dict(m) for m in messages])
        return self.replies[min(len(self.sent) - 1, len(self.replies) - 1)]


class PrefillRefusingProvider:
    """Refuses a trailing assistant turn, the way some providers do."""

    name = "refuser"

    def __init__(self) -> None:
        self.calls = 0

    async def complete(self, system: str, messages: list[dict[str, str]]) -> str:
        self.calls += 1
        if messages[-1]["role"] == "assistant":
            raise ProviderError("400 trailing assistant turn", "rejected")
        return json.dumps({"answer": "Plainly asked, plainly answered."})


def test_the_assistant_turn_is_opened_as_a_json_object():
    provider = RecordingProvider(['"answer": "Two credentials state <EMAIL_1>."}'])
    answer = ask(Assistant(providers=[provider]))
    assert answer.answer == "Two credentials state deepak@example.com."
    assert provider.sent[-1][-1] == {"role": "assistant", "content": "{"}


def test_a_provider_that_refuses_the_prefill_is_asked_plainly():
    provider = PrefillRefusingProvider()
    answer = ask(Assistant(providers=[provider]))
    assert answer.answer == "Plainly asked, plainly answered."
    assert provider.calls == 2


def test_prose_after_the_repair_turn_is_an_answer_not_a_loop():
    provider = ScriptedProvider(["I cannot answer that from these credentials."])
    answer = ask(Assistant(providers=[provider]))
    assert answer.answer == "I cannot answer that from these credentials."
    assert provider.calls == 2


def test_an_unanswerable_question_can_say_so():
    provider = ScriptedProvider([json.dumps({"answer": "Your credentials do not state that.", "proposals": []})])
    assert ask(Assistant(providers=[provider])).answer == "Your credentials do not state that."


CONTEXT_TEXT = """Graph context:
- dateOfBirth: <DOB_1>
- email: <EMAIL_1>
- name: <NAME_1>
Conflicts:
- c1 (dateOfBirth): claim-26=<DOB_1> vs claim-25=<DOB_2>
Credentials: cred-1, cred-2"""


def test_a_lookup_with_a_whole_question_finds_the_attribute():
    # The model often passes the question through instead of the attribute name.
    assert _Toolbox(CONTEXT_TEXT).call("lookup_attribute", "What is my name?") == "- name: <NAME_1>"


def test_a_missed_lookup_shows_the_context_instead_of_a_dead_end():
    # "No credential states x" reads as an empty graph, and the model gives up.
    answer = _Toolbox(CONTEXT_TEXT).call("lookup_attribute", "passport number")
    assert "No attribute matched" in answer
    assert "- name: <NAME_1>" in answer


def test_the_prompt_answers_with_placeholders_rather_than_refusing():
    assert "Your name is <NAME_1>." in SYSTEM_PROMPT
    assert "never tell the user you do not know a value that appears in the context" in SYSTEM_PROMPT


def test_an_answer_that_quotes_a_placeholder_is_restored():
    provider = ScriptedProvider([json.dumps({"answer": "Your name is <NAME_1>.", "proposals": []})])
    assert ask(Assistant(providers=[provider])).answer == "Your name is B P Deepak."


def test_a_refusal_is_replaced_by_the_value_the_context_holds():
    # The model refused even though the name was in the context; the user still gets it.
    provider = ScriptedProvider([json.dumps({"answer": "Your credentials do not state that.", "proposals": []})])
    answer = ask(Assistant(providers=[provider]), "What is my name?")
    assert answer.answer == "Your name is B P Deepak."


def test_a_refusal_stands_when_the_context_really_lacks_the_attribute():
    provider = ScriptedProvider([json.dumps({"answer": "Your credentials do not state that.", "proposals": []})])
    answer = ask(Assistant(providers=[provider]), "What is my passport number?")
    assert answer.answer == "Your credentials do not state that."


def test_a_conflict_question_is_answered_from_the_context():
    provider = ScriptedProvider([json.dumps({"answer": "I do not have enough information.", "proposals": []})])
    answer = ask(Assistant(providers=[provider]), "What do my credentials disagree about?")
    assert "dateOfBirth" in answer.answer and "disagree about" in answer.answer


# --- expiry, privacy and ids: what the retest found wrong -------------------

EXPIRING = GraphContext(
    attributes={"name": "B P Deepak", "dateOfBirth": "1990-01-01"},
    credentials=[
        CredentialView(
            id="8f14e45f-ceea-467a-9f0a-1b2c3d4e5f60",
            issuer="Government of India",
            type="Passport",
            expiration_date="2019-04-02",
            expired=True,
            claims=[ClaimView(attribute="dateOfBirth", value="1990-01-01")],
        ),
        CredentialView(
            id="c9f0f895-fb98-4a0d-8b1c-2d3e4f5a6b7c",
            issuer="Karnataka RTO",
            type="Driving Licence",
            expiration_date="2030-01-01",
            expired=False,
            claims=[ClaimView(attribute="fullName", value="B P Deepak")],
        ),
    ],
)


def ask_expiring(assistant: Assistant, question: str, reveal: bool = False):
    return asyncio.run(assistant.ask(question, EXPIRING, reveal))


def test_an_expired_credential_reaches_the_model():
    # The retest found the assistant never considered expiry: the expired credential
    # was simply absent from the context it reasoned over.
    rendered = _render_context(EXPIRING, Pseudonymizer())
    assert "Passport from Government of India, expires 2019-04-02 (expired)" in rendered
    # Sentence casing is the dashboard's, so a credential reads the same in both places.
    assert "Driving licence from Karnataka RTO, expires 2030-01-01 (valid)" in rendered


def test_a_schema_type_name_reaches_the_model_as_words():
    # The retest found the assistant writing "MembershipCredential" and timestamps into
    # sentences meant for a person: the graph stores the schema's own names and
    # RFC3339 dates, and the model repeated both.
    context = GraphContext(
        attributes={},
        credentials=[
            CredentialView(
                id="a1", issuer="Acme Union", type="MembershipCredential",
                expiration_date="2026-02-01T00:00:00Z", expired=False, claims=[],
            ),
            CredentialView(
                id="a2", issuer="Example University", type="UniversityDegreeCredential",
                expiration_date="2030-01-01", expired=False, claims=[],
            ),
            CredentialView(
                id="a3", issuer="Google", type="OIDCCredential",
                expiration_date="", expired=False, claims=[],
            ),
        ],
    )
    rendered = _render_context(context, Pseudonymizer())
    assert "Membership from Acme Union, expires 2026-02-01 (valid)" in rendered
    assert "University degree from Example University, expires 2030-01-01 (valid)" in rendered
    assert "Sign-in account from Google, no expiration date (valid)" in rendered
    # Nothing the user has never seen: no schema class name, no timestamp.
    for raw in ("MembershipCredential", "UniversityDegreeCredential", "OIDCCredential", "Credential from"):
        assert raw not in rendered
    assert "T00:00:00Z" not in rendered


def test_a_spaced_type_is_named_the_way_the_dashboard_names_it():
    # The dashboard's credentialTitle drops the trailing "Credential" and sentence-cases
    # the rest, so "Employment Credential" is "Employment" there; the assistant has to say
    # the same thing, or one credential has two names and the user trusts neither.
    context = GraphContext(
        attributes={},
        credentials=[CredentialView(id="d1", issuer="Acme Corp", type="Employment Credential", claims=[])],
    )
    rendered = _render_context(context, Pseudonymizer())
    assert "- Employment from Acme Corp" in rendered


def test_an_unreadable_type_still_reads_as_a_credential():
    context = GraphContext(
        attributes={},
        credentials=[CredentialView(id="b1", issuer="Somewhere", type="VerifiableCredential", claims=[])],
    )
    assert "- Credential from Somewhere, no expiration date (valid)" in _render_context(context, Pseudonymizer())


def test_the_fallback_expiry_answer_names_credentials_in_words():
    # When the model refuses, the answer is written here instead, and it has to read
    # the same way the model's would.
    context = GraphContext(
        attributes={},
        credentials=[
            CredentialView(
                id="c1", issuer="Acme Union", type="MembershipCredential",
                expiration_date="2026-02-01T00:00:00Z", expired=True, claims=[],
            )
        ],
    )
    answer = _direct_answer("Which of my credentials is out of date?", context, Pseudonymizer())
    assert answer is not None
    assert "Membership from Acme Union expired on 2026-02-01" in answer
    assert "MembershipCredential" not in answer
    assert "T00:00:00Z" not in answer


def test_out_of_date_is_answered_as_expiry_not_as_a_conflict():
    provider = ScriptedProvider([json.dumps({"answer": "Your credentials do not state that.", "proposals": []})])
    answer = ask_expiring(Assistant(providers=[provider]), "Which of my credentials is out of date?")
    assert "Passport" in answer.answer
    assert "2019-04-02" in answer.answer
    assert "disagree about" not in answer.answer.lower()
    assert not answer.proposals


def test_the_prompt_separates_expiry_from_conflict():
    assert "Out of date is not the same as disagreeing" in SYSTEM_PROMPT
    assert "never say the graph is consistent" in SYSTEM_PROMPT


def test_a_private_value_is_masked_when_private_details_are_hidden():
    provider = ScriptedProvider([json.dumps({"answer": "Your date of birth is <DOB_1>.", "proposals": []})])
    answer = ask_expiring(Assistant(providers=[provider]), "When was I born?")
    assert "1990-01-01" not in answer.answer
    assert "••••••" in answer.answer


def test_a_private_value_is_shown_when_the_user_asked_to_see_it():
    provider = ScriptedProvider([json.dumps({"answer": "Your date of birth is <DOB_1>.", "proposals": []})])
    answer = ask_expiring(Assistant(providers=[provider]), "When was I born?", reveal=True)
    assert "1990-01-01" in answer.answer


def test_a_claim_id_is_never_quoted_back():
    # The retest saw raw claim UUIDs in an answer; the user has never seen them.
    provider = ScriptedProvider(
        [
            json.dumps(
                {
                    "answer": "The value in claim 8f14e45f-ceea-467a-9f0a-1b2c3d4e5f60 is the older one.",
                    "proposals": [],
                }
            )
        ]
    )
    answer = ask_expiring(Assistant(providers=[provider]), "Which value is older?")
    assert "8f14e45f" not in answer.answer
    assert "one of your credentials" in answer.answer
