"""The identity assistant: reads what the caller sends, proposes, never writes.

Three rules shape it.

1. The model sees pseudonymised values (see pseudonymize.py).
2. Its only tools are parameterised reads over the context that arrived with the
   question. It never writes Cypher, and it never sees a database.
3. Anything that would change the graph comes back as a proposal the user clicks.
   Only the frontend's mutation call changes anything.

Groq is the primary provider and Gemini the fallback, both on free tiers. On a
429 or an outage the caller gets a plain "busy" answer instead of an error, which
is what the dashboard shows.
"""

from __future__ import annotations

import json
import logging
import re
from dataclasses import dataclass, field
from typing import Protocol

import httpx

from app.config import Settings
from app.features import canonical
from app.pseudonymize import Pseudonymizer, is_private
from app.schemas import AskResponse, CredentialView, GraphContext, Proposal

logger = logging.getLogger(__name__)

GROQ_URL = "https://api.groq.com/openai/v1/chat/completions"
GEMINI_URL = "https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent"

# MAX_STEPS bounds the tool loop: a model that keeps asking for tools must not
# keep the request (and a free-tier quota) alive.
MAX_STEPS = 3

# ASSISTANT_PROMPT_VERSION identifies this prompt and reply protocol. graph-engine
# puts it in the answer cache key, so changing the prompt invalidates answers that
# were produced by the previous one instead of serving them for hours.
ASSISTANT_PROMPT_VERSION = "2026-12-23.1"

# MAX_OUTPUT_TOKENS is generous on purpose. A JSON answer with one proposal runs to a
# few hundred tokens, and a reply cut off mid-object cannot be parsed at all: a tight
# budget turns a small model's long-winded answer into an unreadable one.
MAX_OUTPUT_TOKENS = 1200

# REPAIR_PROMPT is the one correction a model gets when its reply is not the object the
# instructions asked for. Small free models stop mid-object or wrap it in a fence; one
# explicit correction fixes that far more often than retrying the same request does.
REPAIR_PROMPT = (
    "That reply could not be read. Answer with one JSON object only, no prose and no code "
    'fence: either {"tool": "<name>", "argument": "<text>"} or '
    '{"answer": "<two or three sentences>", "proposals": []}. If the graph context does not '
    'cover the question, say exactly that in the answer field: '
    '{"answer": "Your credentials do not state that.", "proposals": []}.'
)

# MAX_CONTEXT_CHARS bounds the prompt. The caller sends one value per attribute, but a
# large graph must not turn one question into a huge token bill.
MAX_CONTEXT_CHARS = 6000

SYSTEM_PROMPT = """You answer questions about one person's identity graph.

The values in the context are placeholders such as <NAME_1> and <EMAIL_2>. They are
not missing data: each one IS the value, and the system swaps it back for the real
text before the user reads your answer. So answer with the placeholder in place, and
never tell the user you do not know a value that appears in the context.

You have three read-only tools. To use one, reply with JSON only:
  {"tool": "lookup_attribute", "argument": "<attribute name>"}
  {"tool": "explain_conflict", "argument": "<conflict id>"}
  {"tool": "list_credentials", "argument": ""}

When you can answer, reply with JSON only:
  {"answer": "<two or three sentences>",
   "proposals": [{"kind": "resolve_conflict", "conflict_id": "<id>",
                  "preferred_claim_id": "<one of the claim ids shown for that conflict>",
                  "note": "<why>"}]}

Proposals are suggestions for the user to approve; you never apply them. A
proposal must name a claim id that appears in the context: anything else is
discarded. Leave proposals empty when the question needs no change. Never invent a
value, a credential or a conflict that is not in the context.

The context also lists the credentials themselves, one line each:
  - Passport from Government of India, expires 2019-04-02 (expired): fullName=<NAME_1>, dateOfBirth=<DOB_1> (private)
Read those lines. They say which credential states what, when it stops being
valid, and which of its claims are private.

Out of date is not the same as disagreeing, and you must not treat them alike:
- A conflict is two credentials stating different values for one attribute.
- An expiry is one credential past its expiration date. That is not a conflict,
  and its claims are not wrong: they are old. An expired credential is still
  evidence, and it is the one to replace.
When a question asks what is out of date, expired, stale or still valid, answer
about expiry: name the credentials whose line says (expired), with their issuer,
type and expiration date, and say that a current copy is what to get. Never
answer that question with a conflict, and never say the graph is consistent
while an expired credential is in the context.

A claim marked (private) is hidden from the user unless they turned on "show
private details", and the system shows it to them as dots. So do not write that
value out and do not describe it: say it is private, and let the screen show
whatever it shows. Never guess a private value either.

Never quote a claim id, a conflict id or a credential id in your answer. The user
has never seen those ids. Refer to a credential by its issuer and type ("your
passport from the Government of India") and to a conflict by the attribute it is
about.

Worked example 1. Context lists "- name: <NAME_1>", question "What is my name?".
The right reply is:
  {"answer": "Your name is <NAME_1>.", "proposals": []}
Not "I do not have your name": the name is right there as a placeholder.

Worked example 2. Context lists "email: <EMAIL_1>" and one conflict on dateOfBirth,
question "which date of birth is right?", a good reply is:
  {"tool": "lookup_attribute", "argument": "dateOfBirth"}
and, once the tool result comes back, a good final reply is:
  {"answer": "<DATE_1> appears in one credential and <DATE_2> in another; the
   conflict on dateOfBirth is the one to settle.",
   "proposals": [{"kind": "resolve_conflict", "conflict_id": "<id from the context>",
                  "preferred_claim_id": "<claim id from the context>",
                  "note": "<why that claim wins>"}]}

Worked example 3. Context lists a Passport from the Government of India that
expires 2019-04-02 (expired) and a Driving Licence that expires 2030-01-01
(valid), and no conflict. Question "which of my credentials is out of date?".
The right reply is:
  {"answer": "Your passport from the Government of India expired on 2019-04-02,
   so it is the one out of date. Your driving licence is valid until 2030-01-01.
   Your credentials do not disagree about anything here: one is simply old.",
   "proposals": []}
Not "your credentials do not disagree" on its own, and not a conflict proposal.

The question is never an attribute name. Read the context first, then answer about
what is in it. Only when the attribute the question asks about is genuinely absent
from the context do you say so, and then name what you looked for:
{"answer": "No credential states <the attribute you looked for>.", "proposals": []}.
Never reply in prose."""


# Provider error kinds. The dashboard shows a different message for each, because
# "busy, try again" and "this key or model is wrong" need different actions.
KIND_QUOTA = "quota"
KIND_REJECTED = "rejected"
KIND_UNREACHABLE = "unreachable"
KIND_EMPTY = "empty"


class ProviderError(Exception):
    """The model could not answer, with the kind of failure and the provider's words.

    kind is one of KIND_QUOTA (rate limited or out of credit), KIND_REJECTED (the
    provider refused the request: bad key, unknown model, malformed body),
    KIND_UNREACHABLE (network, DNS, timeout) or KIND_EMPTY (an answer with no text).
    """

    def __init__(self, message: str, kind: str = KIND_REJECTED) -> None:
        super().__init__(message)
        self.kind = kind


class Provider(Protocol):
    """What the assistant needs from a language model."""

    name: str

    async def complete(self, system: str, messages: list[dict[str, str]]) -> str: ...


@dataclass
class GroqProvider:
    """Groq's OpenAI-compatible chat completions (free tier)."""

    api_key: str
    model: str
    timeout: float = 20.0
    name: str = "groq"

    async def complete(self, system: str, messages: list[dict[str, str]]) -> str:
        payload = {
            "model": self.model,
            "temperature": 0.1,
            "max_tokens": MAX_OUTPUT_TOKENS,
            "messages": [{"role": "system", "content": system}, *messages],
        }
        try:
            async with httpx.AsyncClient(timeout=self.timeout) as client:
                resp = await client.post(GROQ_URL, json=payload, headers={"Authorization": f"Bearer {self.api_key}"})
        except httpx.HTTPError as err:
            raise ProviderError(f"groq unreachable: {type(err).__name__}", KIND_UNREACHABLE) from err
        if resp.status_code == 429:
            raise ProviderError(f"groq rate limited: {_provider_text(resp)}", KIND_QUOTA)
        if resp.status_code >= 500:
            raise ProviderError(f"groq unavailable ({resp.status_code}): {_provider_text(resp)}", KIND_UNREACHABLE)
        if resp.status_code >= 400:
            raise ProviderError(
                f"groq refused model {self.model} ({resp.status_code}): {_provider_text(resp)}", KIND_REJECTED
            )
        return _first_text(resp.json())


@dataclass
class GeminiProvider:
    """Gemini's generateContent (free tier), used when Groq is unavailable."""

    api_key: str
    model: str
    timeout: float = 20.0
    name: str = "gemini"

    async def complete(self, system: str, messages: list[dict[str, str]]) -> str:
        # Gemini has no system role in this API: the instructions go in as user text.
        contents = [{"role": "user", "parts": [{"text": system}]}]
        for message in messages:
            role = "model" if message["role"] == "assistant" else "user"
            contents.append({"role": role, "parts": [{"text": message["content"]}]})
        payload = {"contents": contents, "generationConfig": {"temperature": 0.1, "maxOutputTokens": MAX_OUTPUT_TOKENS}}
        try:
            async with httpx.AsyncClient(timeout=self.timeout) as client:
                resp = await client.post(
                    GEMINI_URL.format(model=self.model), json=payload, headers={"x-goog-api-key": self.api_key}
                )
        except httpx.HTTPError as err:
            raise ProviderError(f"gemini unreachable: {type(err).__name__}", KIND_UNREACHABLE) from err
        if resp.status_code == 429:
            raise ProviderError(f"gemini rate limited: {_provider_text(resp)}", KIND_QUOTA)
        if resp.status_code >= 500:
            raise ProviderError(f"gemini unavailable ({resp.status_code}): {_provider_text(resp)}", KIND_UNREACHABLE)
        if resp.status_code >= 400:
            raise ProviderError(
                f"gemini refused model {self.model} ({resp.status_code}): {_provider_text(resp)}", KIND_REJECTED
            )
        body = resp.json()
        try:
            return body["candidates"][0]["content"]["parts"][0]["text"]
        except (KeyError, IndexError) as err:
            raise ProviderError(f"gemini returned no text: {_provider_text(resp)}", KIND_EMPTY) from err


def _provider_text(response: httpx.Response) -> str:
    """The provider's own error text, trimmed. It is what makes a failure diagnosable."""
    try:
        return " ".join(response.text.split())[:300]
    except Exception:  # noqa: BLE001 - never let logging the error raise
        return "<unreadable body>"


def build_providers(settings: Settings) -> list[Provider]:
    """Providers in the order they are tried: Groq first, Gemini as the fallback."""
    providers: list[Provider] = []
    if settings.groq_api_key:
        providers.append(GroqProvider(api_key=settings.groq_api_key, model=settings.groq_model, timeout=settings.llm_timeout_seconds))
    if settings.gemini_api_key:
        providers.append(GeminiProvider(api_key=settings.gemini_api_key, model=settings.gemini_model, timeout=settings.llm_timeout_seconds))
    return providers


@dataclass
class Assistant:
    """Answers a question about a graph slice, with a bounded read-only tool loop."""

    providers: list[Provider] = field(default_factory=list)

    @property
    def enabled(self) -> bool:
        return bool(self.providers)

    @property
    def provider_name(self) -> str:
        return self.providers[0].name if self.providers else "none"

    @property
    def provider_model(self) -> str:
        """The model name the first provider is asked for, for /health and the cache key."""
        return getattr(self.providers[0], "model", "") if self.providers else ""

    async def ask(self, question: str, context: GraphContext, reveal_private: bool = False) -> AskResponse:
        if not self.providers:
            raise ProviderError("no provider configured")
        hidden = Pseudonymizer(reveal_private=reveal_private)
        # Render first, so the values in the graph are the ones the question is scrubbed
        # against: people type their own email into a question.
        rendered = _render_context(context, hidden)
        asked = hidden.hide_known(question)
        # Counts only, never values: this is how a support log answers "did the graph
        # context actually arrive, and was it empty?" without exposing the data.
        logger.info(
            "assistant asked: attributes=%d conflicts=%d credentials=%d expired=%d private=%s prompt_chars=%d",
            len(context.attributes), len(context.conflicts), len(context.credentials),
            sum(1 for credential in context.credentials if credential.expired),
            "revealed" if reveal_private else "masked", len(rendered),
        )
        messages = [{"role": "user", "content": rendered + "\n\nQuestion: " + asked}]
        last_error: ProviderError | None = None
        for provider in self.providers:
            try:
                # Each provider starts from the original messages: a provider that
                # failed half way must not leave its partial conversation behind.
                answer = await self._run(provider, list(messages), hidden, context)
                return _without_ids(_rescue(answer, asked, context, hidden), context)
            except ProviderError as err:
                # The provider's own words are in the message: without them a bad model
                # name and a rate limit look the same in the logs.
                logger.warning("assistant provider %s failed (%s): %s", provider.name, err.kind, err)
                last_error = err
        raise last_error or ProviderError("no provider answered")

    async def _complete(self, provider: Provider, messages: list[dict[str, str]], prefill: bool) -> str:
        """Ask the model, opening the JSON object for it when asked to.

        A small model left to itself writes prose about the question. Opening the
        assistant turn with "{" leaves it no room to do anything but continue the
        object. A provider that refuses a trailing assistant turn gets one plain
        request instead, so this can never be the reason a question fails.
        """
        if not prefill:
            return await provider.complete(SYSTEM_PROMPT, messages)
        opened = [*messages, {"role": "assistant", "content": "{"}]
        try:
            return "{" + await provider.complete(SYSTEM_PROMPT, opened)
        except ProviderError as err:
            if err.kind != KIND_REJECTED:
                raise
            logger.info("provider %s refused the JSON prefill, asking plainly", provider.name)
            return await provider.complete(SYSTEM_PROMPT, messages)

    async def _run(
        self, provider: Provider, messages: list[dict[str, str]], hidden: Pseudonymizer, context: GraphContext
    ) -> AskResponse:
        context_tools = _Toolbox(messages[0]["content"])
        repaired = False
        for _ in range(MAX_STEPS):
            reply = await self._complete(provider, messages, prefill=not repaired)
            messages.append({"role": "assistant", "content": reply})
            parsed = _parse_reply(reply)
            if parsed is None or not _usable(parsed):
                if not repaired:
                    messages.append({"role": "user", "content": REPAIR_PROMPT})
                    repaired = True
                    continue
                # Raw JSON is never an answer: a half-written object shown as prose is
                # worse than saying the model did not produce one.
                text = reply.strip()
                if parsed is None and text and not _looks_like_json(reply):
                    return AskResponse(answer=hidden.restore(text), provider=provider.name)
                raise ProviderError(
                    f"{provider.name} returned no usable answer: {_short(reply)}", KIND_EMPTY
                )
            if "tool" in parsed:
                result = context_tools.call(str(parsed.get("tool", "")), str(parsed.get("argument", "")))
                messages.append({"role": "user", "content": f"Tool result:\n{result}"})
                continue
            return AskResponse(
                answer=hidden.restore(str(parsed.get("answer", "")).strip()),
                provider=provider.name,
                proposals=_proposals(parsed.get("proposals"), hidden, context),
            )
        return AskResponse(answer="I could not finish that within the steps I am allowed.", provider=provider.name)


@dataclass
class _Toolbox:
    """The three read-only tools, answering from the context sent with the question."""

    context_text: str

    def call(self, tool: str, argument: str) -> str:
        if tool == "list_credentials":
            return self.context_text
        if tool == "lookup_attribute":
            return _lookup(self.context_text, argument)
        if tool == "explain_conflict":
            return _lookup(self.context_text, argument)
        return f"Unknown tool {tool}. Use lookup_attribute, explain_conflict or list_credentials."


def _render_context(context: GraphContext, hidden: Pseudonymizer) -> str:
    lines = ["Graph context:"]
    for attribute, value in sorted(context.attributes.items()):
        mark = " (private)" if is_private(attribute) else ""
        lines.append(f"- {_plain(attribute)}: {hidden.hide(attribute, str(value))}{mark}")
    if context.credentials:
        lines.append("Credentials:")
        for credential in context.credentials:
            lines.append(_credential_line(credential, hidden))
    if context.conflicts:
        lines.append("Conflicts:")
        for conflict in context.conflicts:
            lines.append(
                f"- {_plain(conflict.conflict_id)} ({_plain(conflict.attribute)}): "
                f"{_plain(conflict.claim_a_id)}="
                f"{hidden.hide(conflict.attribute, conflict.claim_a_value)} vs "
                f"{_plain(conflict.claim_b_id)}="
                f"{hidden.hide(conflict.attribute, conflict.claim_b_value)}"
            )
    text = "\n".join(lines)
    if len(text) > MAX_CONTEXT_CHARS:
        text = text[:MAX_CONTEXT_CHARS] + "\n(context truncated)"
    return text


# _CAMEL and _ACRONYM split a type name the way the dashboard's credentialTitle does,
# so a credential reads the same in an answer as it does on the card.
_CAMEL = re.compile(r"([a-z\d])([A-Z])")
_ACRONYM = re.compile(r"([A-Z]+)([A-Z][a-z])")
_ACRONYM_WORD = re.compile(r"[A-Z]{2,}")
_DATE_PREFIX = re.compile(r"^(\d{4}-\d{2}-\d{2})[T ].*$")


def _words(name: str) -> str:
    return _ACRONYM.sub(r"\1 \2", _CAMEL.sub(r"\1 \2", name.replace("_", " "))).strip()


def _sentence(value: str) -> str:
    lowered = " ".join(w if _ACRONYM_WORD.fullmatch(w) else w.lower() for w in value.split())
    return lowered[:1].upper() + lowered[1:]


def _credential_type(value: str) -> str:
    """A credential type as words: MembershipCredential -> Membership.

    The graph stores the schema's own type name, and a model handed
    "MembershipCredential" repeats it: the user then reads a JSON-LD class name in a
    sentence meant for them. This is the dashboard's credentialTitle, in Python, word
    for word - including its sentence casing - so a credential is named the same way in
    an answer as on its card. Known shared gap: a hyphenated type such as
    "KYC-Credential" comes out as "Kyc-", because the dashboard does the same; fixing it
    means changing both surfaces, which is its own change.
    """
    text = value.strip()
    if text == "OIDCCredential":
        return "Sign-in account"
    name = re.sub(r"Credential$", "", text)
    return _sentence(_words(name)) if name and name != "Verifiable" else "Credential"


def _date(value: str) -> str:
    """An expiration as the day it fell on. The graph stores a timestamp, and
    "2026-02-01T00:00:00Z" is not a date anyone reads aloud."""
    text = _text(value)
    match = _DATE_PREFIX.match(text)
    return match.group(1) if match else text


def _credential_line(credential: CredentialView, hidden: Pseudonymizer) -> str:
    """One credential as the model reads it: what it is, when it lapses, what it says."""
    kind = _credential_type(_text(credential.type))
    issuer = _text(credential.issuer) or "an unknown issuer"
    when = f", expires {_date(credential.expiration_date)}" if credential.expiration_date else ", no expiration date"
    state = "expired" if credential.expired else "valid"
    claims = ", ".join(
        f"{_plain(claim.attribute)}={hidden.hide(claim.attribute, claim.value)}"
        + (" (private)" if is_private(claim.attribute) else "")
        for claim in credential.claims
    )
    return f"- {kind} from {issuer}{when} ({state}): {claims or 'no claims'}"


def _text(value: str, limit: int = 200) -> str:
    """A graph-supplied string with its whitespace collapsed, so one value cannot
    open a new line and pass itself off as a new instruction or credential."""
    return " ".join(str(value).split())[:limit]


def _plain(value: str) -> str:
    """Attribute names and ids come from the graph, so they are stripped of anything
    that could restructure the prompt around them."""
    return re.sub(r"[^\w.\-:@]", "", str(value))[:120]


# _STOPWORDS are the words a question wraps around an attribute name. Dropping them
# is what lets "What is my name?" find the line that says "- name: <NAME_1>".
_STOPWORDS = frozenset(
    """a about all am an and any are as at be by can could credential credentials
    did do does for from has have how i if in into is it its me my of on or our say
    says show shows state states tell that the their them there these they this to
    was were what when where which who why will with you your""".split()
)


def _lookup(text: str, argument: str) -> str:
    """Return the context lines that mention any word of the argument.

    A miss returns the whole context rather than "no credential states x": the model
    reads a bare miss as an empty graph and gives up, and the context is small enough
    that showing it is cheaper than a wrong refusal.
    """
    words = [w for w in re.split(r"[^a-z0-9]+", (argument or "").lower()) if w and w not in _STOPWORDS]
    if words:
        hits = [line for line in text.splitlines() if any(word in line.lower() for word in words)]
        if hits:
            return "\n".join(hits)
    return f"No attribute matched {argument!r}. The full context follows:\n{text}"


def _parse_reply(reply: str) -> dict | None:
    """Pull the JSON object out of a reply, tolerating a code fence and trailing prose.

    The first complete object is decoded, so an answer followed by commentary still
    reads, and a reply cut off mid-object is refused instead of half-parsed.
    """
    text = _strip_fence(reply)
    start = text.find("{")
    if start < 0:
        return None
    try:
        parsed, _ = json.JSONDecoder().raw_decode(text[start:])
    except json.JSONDecodeError:
        return None
    return parsed if isinstance(parsed, dict) else None


def _strip_fence(reply: str) -> str:
    """Drop a ```json wrapper if the model added one."""
    text = reply.strip()
    fence = re.match(r"^```[A-Za-z]*\s*(.*?)(?:```)?$", text, re.DOTALL)
    return fence.group(1).strip() if fence else text


def _looks_like_json(reply: str) -> bool:
    """True when the reply was meant to be JSON, so prose handling must not apply."""
    text = _strip_fence(reply)
    return text.startswith("{") or text.startswith("[")


def _usable(parsed: dict) -> bool:
    """A parsed object is usable if it asks for a tool, answers, or proposes something."""
    if str(parsed.get("tool", "")).strip():
        return True
    if str(parsed.get("answer", "")).strip():
        return True
    proposals = parsed.get("proposals")
    return isinstance(proposals, list) and bool(proposals)


def _short(text: str, limit: int = 200) -> str:
    """The reply's own words, one line, for the log."""
    return " ".join(text.split())[:limit]


# _EXPIRY_WORDS are how a question asks about expiration rather than disagreement.
# "Which of my credentials is out of date?" is one of the questions the dashboard
# offers, so this has to be answered about expiry even when the model refuses.
_EXPIRY_WORDS = frozenset(
    {"expire", "expired", "expires", "expiring", "expiry", "expiration", "outdated", "stale", "lapsed", "lapse"}
)

# _UUID is the shape of a claim, conflict or credential id. A model that quotes one
# hands the user an identifier they have never seen.
_UUID = re.compile(r"\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b")

# _REFUSALS are the shapes a model uses when it decides it cannot answer. They are
# checked against the answer text, because a model that has the value in front of it
# can still decide the value is missing.
_REFUSALS = (
    "your credentials do not state that",
    "no credential states",
    "i do not have",
    "i don't have",
    "not enough information",
)


def _rescue(answer: AskResponse, question: str, context: GraphContext, hidden: Pseudonymizer) -> AskResponse:
    """Replace a refusal with the answer the context already holds.

    A question naming one attribute the context carries has a factual answer, and it
    is the answer the user asked for. When the model refuses anyway, reading the
    context here is both more useful and honest: if the attribute is not there, the
    refusal stands, and if it is, the user gets it.
    """
    text = answer.answer.strip().lower()
    if not any(text.startswith(refusal) or refusal in text for refusal in _REFUSALS):
        return answer
    direct = _direct_answer(question, context, hidden)
    if direct is None:
        return answer
    # The direct answer quotes placeholders, so it is restored the same way a model
    # answer is: the user reads their own values.
    return AskResponse(answer=hidden.restore(direct), provider=answer.provider, proposals=answer.proposals)


def _direct_answer(question: str, context: GraphContext, hidden: Pseudonymizer) -> str | None:
    """Answer a question that names one attribute the context carries, without a model."""
    words = {w for w in re.split(r"[^a-z0-9]+", question.lower()) if w and w not in _STOPWORDS}
    if not words:
        return None
    asked_expiry = bool(words & _EXPIRY_WORDS) or "out of date" in question.lower()
    if asked_expiry and context.credentials:
        expired = [credential for credential in context.credentials if credential.expired]
        if expired:
            listed = "; ".join(
                f"{_credential_type(_text(credential.type)) or 'a credential'} "
                f"from {_text(credential.issuer) or 'an unknown issuer'}"
                + (f" expired on {_date(credential.expiration_date)}" if credential.expiration_date else " has expired")
                for credential in expired
            )
            return (
                f"Out of date: {listed}. That is an expiry, not a disagreement: what those credentials "
                "state is old rather than disputed, and a current copy is what to get."
            )
        return "None of your credentials is out of date: every one of them is still valid."

    asked_conflict = words & {"disagree", "conflict", "conflicts", "contradict", "differ", "different"}
    if asked_conflict and context.conflicts:
        lines = []
        for conflict in context.conflicts:
            a = hidden.hide(conflict.attribute, conflict.claim_a_value)
            b = hidden.hide(conflict.attribute, conflict.claim_b_value)
            lines.append(f"{_plain(conflict.attribute)}: {a} in one credential and {b} in another")
        return "Your credentials disagree about " + "; ".join(lines) + "."

    matches = [a for a in context.attributes if canonical(a) in words or any(w in canonical(a) for w in words)]
    if len(matches) != 1:
        return None
    attribute = matches[0]
    value = hidden.hide(attribute, context.attributes[attribute])
    return f"Your {_plain(attribute)} is {value}."


def _without_ids(answer: AskResponse, context: GraphContext) -> AskResponse:
    """Take claim, conflict and credential ids out of the words the user reads.

    The ids stay in the context because a proposal has to name a claim that exists,
    but they belong in the structured proposal, not in a sentence: the dashboard
    never shows them, so an answer that quotes one looks like a leak of internal
    state.
    """
    known = {conflict.claim_a_id for conflict in context.conflicts}
    known |= {conflict.claim_b_id for conflict in context.conflicts}
    known |= {conflict.conflict_id for conflict in context.conflicts}
    known |= {credential.id for credential in context.credentials}
    known.discard("")

    def clean(text: str) -> str:
        for raw in sorted(known, key=len, reverse=True):
            text = text.replace(raw, "one of your credentials")
        return _UUID.sub("one of your credentials", text)

    return AskResponse(
        answer=clean(answer.answer),
        provider=answer.provider,
        proposals=[
            Proposal(
                kind=proposal.kind,
                conflict_id=proposal.conflict_id,
                preferred_claim_id=proposal.preferred_claim_id,
                note=clean(proposal.note),
            )
            for proposal in answer.proposals
        ],
    )


def _proposals(raw: object, hidden: Pseudonymizer, context: GraphContext) -> list[Proposal]:
    """Keep only well-formed proposals that name a claim the context actually has.

    A model that invents a claim id would produce a proposal the mutation always
    rejects, so it is dropped here rather than offered to the user.
    """
    if not isinstance(raw, list):
        return []
    claims = {
        conflict.conflict_id: {conflict.claim_a_id, conflict.claim_b_id} - {""}
        for conflict in context.conflicts
    }
    out: list[Proposal] = []
    for item in raw[:3]:
        if not isinstance(item, dict) or item.get("kind") != "resolve_conflict":
            continue
        conflict_id = str(item.get("conflict_id", "")).strip()
        preferred = str(item.get("preferred_claim_id", "")).strip()
        if not conflict_id or not preferred:
            continue
        if preferred not in claims.get(conflict_id, set()):
            logger.info("dropping a proposal that names a claim outside the context")
            continue
        out.append(
            Proposal(
                kind="resolve_conflict",
                conflict_id=conflict_id,
                preferred_claim_id=preferred,
                note=hidden.restore(str(item.get("note", "")).strip()),
            )
        )
    return out


def _first_text(body: dict) -> str:
    try:
        return body["choices"][0]["message"]["content"]
    except (KeyError, IndexError) as err:
        raise ProviderError("groq returned no text") from err
