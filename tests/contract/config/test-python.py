"""Contract test: config normalisation against tests/fixtures/config."""

from __future__ import annotations

import json
import pathlib

from spider_proxy import load_config

ROOT = pathlib.Path(__file__).resolve().parents[3]
FIXTURES = ROOT / "tests" / "fixtures" / "config"


def test_config_normalisation_contract():
    expected = json.loads((FIXTURES / "expected.json").read_text(encoding="utf-8"))
    config = load_config(FIXTURES / "spider-proxy.yaml")
    actual = config.to_contract_dict()
    assert actual == expected
    assert isinstance(actual["config"]["scheduler"]["betaAlpha"], int)
    assert isinstance(actual["config"]["scheduler"]["failureThreshold"], float)
    assert config.nodes[0].endpoint == "https://a.example.test"
