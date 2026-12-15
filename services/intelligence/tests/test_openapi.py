"""The committed contract must match the app it describes."""

from __future__ import annotations

from pathlib import Path

import pytest

yaml = pytest.importorskip("yaml")

CONTRACT = Path(__file__).resolve().parents[3] / "api" / "openapi" / "intelligence.v1.yaml"


@pytest.mark.skipif(not CONTRACT.exists(), reason="contract not exported yet")
def test_the_contract_is_up_to_date():
    import sys

    sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
    from export_openapi import render

    committed = yaml.safe_load(CONTRACT.read_text())
    live = yaml.safe_load(render())
    assert live == committed, "run `python scripts/export_openapi.py` after changing the API"


@pytest.mark.skipif(not CONTRACT.exists(), reason="contract not exported yet")
def test_the_contract_names_the_endpoints_the_go_client_calls():
    committed = yaml.safe_load(CONTRACT.read_text())
    assert set(committed["paths"]) == {"/health", "/v1/links/score", "/v1/assistant/ask"}
