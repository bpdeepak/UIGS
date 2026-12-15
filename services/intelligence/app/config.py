"""Settings for the intelligence service, read from the environment once.

Defaults are the local development ones, so `uvicorn app.api:app` starts with
nothing set. Like the Go services, APP_ENV fails closed: anything that is not
`development` or `test` is production, and production refuses the development
secret.
"""

from __future__ import annotations

import os
from dataclasses import dataclass

# The same value docker-compose gives both Go services, so a local stack signs
# and verifies with one secret. Production never sees it.
DEV_HMAC_SECRET = "dev_only_internal_secret_change_me_0123456789"

# MIN_SECRET_BYTES matches pkg/auth, which refuses a shorter shared secret too.
MIN_SECRET_BYTES = 32


class ConfigError(RuntimeError):
    """A setting would make the service unsafe or unable to start."""


def _env(name: str, default: str = "") -> str:
    return os.environ.get(name, default).strip()


def _float_env(name: str, default: float) -> float:
    raw = _env(name)
    if raw == "":
        return default
    try:
        return float(raw)
    except ValueError as err:
        raise ConfigError(f"{name} must be a number") from err


def _int_env(name: str, default: int) -> int:
    raw = _env(name)
    if raw == "":
        return default
    try:
        return int(raw)
    except ValueError as err:
        raise ConfigError(f"{name} must be a whole number") from err


@dataclass(frozen=True)
class Settings:
    """Everything the service reads from its environment."""

    app_env: str
    port: int
    hmac_secret: str
    # model_path is empty when no trained model ships: the weighted-Jaccard
    # baseline answers instead, which is also the benchmark the model must beat.
    model_path: str
    link_threshold: float
    max_pairs: int
    # assistant_switch is the operator's kill switch: off turns the assistant off
    # without anyone having to remove the model keys.
    assistant_switch: bool
    groq_api_key: str
    gemini_api_key: str
    groq_model: str
    gemini_model: str
    llm_timeout_seconds: float

    @property
    def production(self) -> bool:
        return self.app_env not in ("development", "test")

    @property
    def assistant_enabled(self) -> bool:
        return self.assistant_switch and bool(self.groq_api_key or self.gemini_api_key)

    def validate(self) -> None:
        problems: list[str] = []
        if len(self.hmac_secret) < MIN_SECRET_BYTES:
            problems.append(f"INTERNAL_HMAC_SECRET must be at least {MIN_SECRET_BYTES} bytes")
        if not 0.0 < self.link_threshold < 1.0:
            problems.append("LINK_THRESHOLD must be between 0 and 1")
        if self.max_pairs < 1:
            problems.append("LINK_MAX_PAIRS must be positive")
        if self.production:
            if self.hmac_secret == DEV_HMAC_SECRET:
                problems.append("INTERNAL_HMAC_SECRET is the development default")
            if self.model_path and not os.path.exists(self.model_path):
                problems.append(f"LINK_MODEL_PATH {self.model_path} does not exist")
        if problems:
            raise ConfigError("; ".join(problems))


def load_settings() -> Settings:
    """Read the environment and reject settings that must never reach production."""
    settings = Settings(
        app_env=_env("APP_ENV") or "production",
        port=_int_env("PORT", 8083),
        hmac_secret=_env("INTERNAL_HMAC_SECRET") or DEV_HMAC_SECRET,
        model_path=_env("LINK_MODEL_PATH"),
        link_threshold=_float_env("LINK_THRESHOLD", 0.6),
        max_pairs=_int_env("LINK_MAX_PAIRS", 200),
        assistant_switch=(_env("ASSISTANT_ENABLED") or "true").lower() not in ("false", "0", "no"),
        groq_api_key=_env("GROQ_API_KEY"),
        gemini_api_key=_env("GEMINI_API_KEY"),
        # Both defaults are checked against the providers' own model lists, because a
        # retired name fails every call while looking like a temporary outage:
        # gpt-oss-20b is on Groq's base plan (10 RPM, 100 RPD, 8K TPM), and
        # gemini-3.8-flash is free of charge on the Gemini free tier. The old defaults
        # were llama-3.3-70b-versatile (enterprise only, contact sales) and
        # gemini-2.0-flash (shut down).
        groq_model=_env("GROQ_MODEL") or "openai/gpt-oss-20b",
        gemini_model=_env("GEMINI_MODEL") or "gemini-3.8-flash",
        llm_timeout_seconds=_float_env("LLM_TIMEOUT_SECONDS", 20.0),
    )
    settings.validate()
    return settings
