from __future__ import annotations

import json

import pytest
from conftest import FIXTURES_DIR
from spider_proxy.config import load_config
from spider_proxy.exceptions import ConfigError


def test_fixture_config_matches_expected():
    expected = json.loads(
        (FIXTURES_DIR / "config" / "expected.json").read_text(encoding="utf-8")
    )
    config = load_config(FIXTURES_DIR / "config" / "spider-proxy.yaml")
    actual = config.to_contract_dict()
    assert actual == expected
    # Preserve JSON scalar types (ints stay ints, booleans stay booleans).
    assert isinstance(actual["config"]["scheduler"]["betaAlpha"], int)
    assert isinstance(actual["config"]["scheduler"]["failureThreshold"], float)
    assert isinstance(actual["nodes"][1]["weight"], int)


def test_fixture_config_relative_resolution_and_secret(monkeypatch):
    monkeypatch.setenv("SP_TEST_SECRET", "env-secret")
    config = load_config(FIXTURES_DIR / "config" / "spider-proxy.yaml")
    assert config.secret == "env-secret"
    # Normalised output keeps the literal config secret (null), not the env value.
    assert config.to_contract_dict()["config"]["auth"]["secret"] is None
    assert [node.id for node in config.nodes] == ["test-a", "test-b"]
    assert config.nodes[0].endpoint == "https://a.example.test"
    assert config.policy_version == 1


def test_relative_paths_resolved_against_config_directory(tmp_path, monkeypatch):
    monkeypatch.delenv("SP_TEST_SECRET", raising=False)
    (tmp_path / "sub").mkdir()
    config_dir = tmp_path / "sub"
    (config_dir / "nodes.yaml").write_text(
        "version: 1\nnodes:\n  - id: n1\n    endpoint: https://n1.test\n",
        encoding="utf-8",
    )
    (config_dir / "policies.yaml").write_text(
        "version: 1\ndefaults: {}\npolicies: []\n", encoding="utf-8"
    )
    main = config_dir / "spider-proxy.yaml"
    main.write_text(
        "version: 1\n"
        "auth:\n  keyId: k1\n"
        "nodesFile: ./nodes.yaml\n"
        "policiesFile: ./policies.yaml\n",
        encoding="utf-8",
    )
    config = load_config(main)
    assert [node.id for node in config.nodes] == ["n1"]
    assert config.policy_defaults == {
        "strategy": "auto",
        "timeoutMs": 25000,
        "maxRetries": 2,
        "affinity": False,
    }
    assert config.policies == []
    assert config.secret is None


def test_no_policies_file_defaults_follow_client_settings():
    config = load_config(
        data={
            "version": 1,
            "auth": {"keyId": "k"},
            "client": {"strategy": "round_robin", "timeoutMs": 12000, "maxRetries": 4},
        }
    )
    assert config.policy_defaults == {
        "strategy": "round_robin",
        "timeoutMs": 12000,
        "maxRetries": 4,
        "affinity": False,
    }
    assert config.policies == []
    assert config.nodes == []


def test_literal_secret_in_config_is_kept_in_normalised_output():
    config = load_config(
        data={"version": 1, "auth": {"keyId": "k", "secret": "literal"}}
    )
    assert config.secret == "literal"
    assert config.to_contract_dict()["config"]["auth"]["secret"] == "literal"


def test_constructor_secret_override_does_not_mutate_output():
    config = load_config(
        data={"version": 1, "auth": {"keyId": "k"}}, secret="override"
    )
    assert config.secret == "override"
    assert config.to_contract_dict()["config"]["auth"]["secret"] is None


def test_programmatic_nodes_and_policies_are_normalised():
    config = load_config(
        data={"version": 1, "auth": {"keyId": "k"}},
        nodes=[
            {"id": "n1", "endpoint": "https://n1.test/", "region": "us-east-1"},
            {"id": "n2", "endpoint": "https://n2.test", "enabled": False, "weight": 25},
        ],
        policies=[
            {
                "domain": "example.com",
                "strategy": "lowest_latency",
                "preferredRegions": ["us-east-1"],
            }
        ],
    )
    assert [node.to_dict() for node in config.nodes] == [
        {
            "id": "n1",
            "region": "us-east-1",
            "endpoint": "https://n1.test/",
            "enabled": True,
            "weight": 100,
        },
        {
            "id": "n2",
            "region": None,
            "endpoint": "https://n2.test",
            "enabled": False,
            "weight": 25,
        },
    ]
    assert config.policies == [
        {
            "domain": "example.com",
            "match": "suffix",
            "strategy": "lowest_latency",
            "timeoutMs": 25000,
            "maxRetries": 2,
            "affinity": False,
            "preferredRegions": ["us-east-1"],
        }
    ]


@pytest.mark.parametrize(
    "data",
    [
        {"version": 2, "auth": {"keyId": "k"}},
        {"version": 1},
        {"version": 1, "auth": {"keyId": ""}},
        {"version": 1, "auth": {"keyId": "k"}, "client": {"strategy": "bogus"}},
        {"version": 1, "auth": {"keyId": "k"}, "client": {"timeoutMs": 10}},
        {"version": 1, "auth": {"keyId": "k"}, "scheduler": {"minSamples": 0}},
        {"version": 1, "auth": {"keyId": "k"}, "retry": {"maxAttempts": 0}},
        {"version": 1, "auth": {"keyId": "k"}, "unknownSection": {}},
        {
            "version": 1,
            "auth": {"keyId": "k"},
            "nodes": [],
        },
    ],
)
def test_invalid_config_raises_config_error(data):
    with pytest.raises(ConfigError):
        load_config(data=data)


def test_duplicate_node_ids_and_bad_endpoint_rejected():
    with pytest.raises(ConfigError):
        load_config(
            data={"version": 1, "auth": {"keyId": "k"}},
            nodes=[
                {"id": "dup", "endpoint": "https://a.test"},
                {"id": "dup", "endpoint": "https://b.test"},
            ],
        )
    with pytest.raises(ConfigError):
        load_config(
            data={"version": 1, "auth": {"keyId": "k"}},
            nodes=[{"id": "bad", "endpoint": "ftp://a.test"}],
        )


def test_missing_nodes_file_raises_config_error(tmp_path):
    main = tmp_path / "spider-proxy.yaml"
    main.write_text(
        "version: 1\nauth:\n  keyId: k\nnodesFile: ./missing.yaml\n",
        encoding="utf-8",
    )
    with pytest.raises(ConfigError):
        load_config(main)


def test_strict_false_ignores_unknown_keys_but_still_uses_proxy_settings():
    data = {
        "version": 1,
        "client": {"strict": False, "timeoutMs": 5000},
        "auth": {"keyId": "k"},
        "extraUnknown": True,
    }
    config = load_config(data=data)
    assert config.config["client"]["strict"] is False
    assert config.config["client"]["timeoutMs"] == 5000
    with pytest.raises(ConfigError):
        load_config(data={**data, "client": {"strict": True}})
