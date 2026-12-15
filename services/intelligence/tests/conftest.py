"""Shared fixtures. APP_ENV is set before anything imports the config."""

from __future__ import annotations

import os
import sys
from pathlib import Path

import pytest

os.environ.setdefault("APP_ENV", "test")
os.environ.setdefault("INTERNAL_HMAC_SECRET", "test_only_internal_secret_0123456789abcdef")
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from app.config import Settings  # noqa: E402
from app.features import Side  # noqa: E402


@pytest.fixture
def settings() -> Settings:
    """Settings a test can rely on, independent of the machine's environment."""
    return Settings(
        app_env="test",
        port=8083,
        hmac_secret="test_only_internal_secret_0123456789abcdef",
        model_path="",
        link_threshold=0.6,
        max_pairs=200,
        assistant_switch=True,
        groq_api_key="",
        gemini_api_key="",
        groq_model="llama-test",
        gemini_model="gemini-test",
        llm_timeout_seconds=5.0,
    )


@pytest.fixture
def deepak() -> Side:
    """The owner's own credential, as the sample data spells it."""
    return Side(
        attributes={
            "name": "B P Deepak",
            "email": "deepakbp1817@gmail.com",
            "phone": "+91 94800 63513",
            "dateOfBirth": "2004-12-26",
            "address.city": "Bengaluru",
        },
        issuer="did:web:ramaiah.example",
        issuance_date="2024-07-01",
    )
