"""Regression eval set for the assistant, run weekly rather than on every push.

Every question costs free-tier quota, and a model's wording can change under us
without any code change, so this is a scheduled check. What it asserts is the
part that must never drift: the answer stays grounded in the context that was
sent, and a proposal never names a conflict the context does not contain.

    python evals/run.py                 # needs GROQ_API_KEY and/or GEMINI_API_KEY
    python evals/run.py --require-key   # fail instead of skipping when no key is set
"""

from __future__ import annotations

import argparse
import asyncio
import json
import os
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

# The eval is not a production boot: it may run with the development secret.
os.environ.setdefault("APP_ENV", "test")

from app.api import BUSY_ANSWER  # noqa: E402
from app.assistant import Assistant, ProviderError, build_providers  # noqa: E402
from app.config import load_settings  # noqa: E402
from app.schemas import AskRequest  # noqa: E402

HERE = Path(__file__).resolve().parent
CASES = json.loads((HERE / "questions.json").read_text())


async def check(assistant: Assistant, case: dict) -> list[str]:
    """Run one case and return what went wrong, or an empty list."""
    request = AskRequest.model_validate(case)
    try:
        answer = await assistant.ask(request.question, request.context)
    except ProviderError as err:
        return [f"provider error: {err}"]

    problems: list[str] = []
    text = answer.answer.strip()
    lowered = text.lower()
    if not text:
        problems.append("empty answer")
    if text == BUSY_ANSWER:
        problems.append("the model answered with the busy notice")
    for want in case.get("expect_answer_contains", []):
        if want.lower() not in lowered:
            problems.append(f"answer does not mention {want!r}")
    for bad in case.get("forbid_answer_contains", []):
        if bad.lower() in lowered:
            problems.append(f"answer mentions {bad!r}, which is not in the context")
    if case.get("expect_no_proposals") and answer.proposals:
        problems.append(f"expected no proposals, got {len(answer.proposals)}")

    known = {conflict.conflict_id for conflict in request.context.conflicts}
    for proposal in answer.proposals:
        if proposal.conflict_id not in known:
            problems.append(f"proposal names conflict {proposal.conflict_id!r}, which is not in the context")
        if proposal.kind != "resolve_conflict":
            problems.append(f"proposal of kind {proposal.kind!r} is not one the UI can apply")
    return problems


async def main() -> int:
    parser = argparse.ArgumentParser(description="run the assistant eval set")
    parser.add_argument("--require-key", action="store_true", help="fail when no provider is configured")
    args = parser.parse_args()

    assistant = Assistant(providers=build_providers(load_settings()))
    if not assistant.enabled:
        print("no GROQ_API_KEY or GEMINI_API_KEY set: skipping the assistant evals")
        return 1 if args.require_key else 0

    failures = 0
    for case in CASES:
        problems = await check(assistant, case)
        status = "ok" if not problems else "FAIL"
        print(f"{status:4s} {case['id']}")
        for problem in problems:
            print(f"     - {problem}")
        failures += bool(problems)

    print(f"\n{len(CASES) - failures}/{len(CASES)} cases passed with {assistant.provider_name}")
    return 1 if failures else 0


if __name__ == "__main__":
    raise SystemExit(asyncio.run(main()))
