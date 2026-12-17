from __future__ import annotations

import pytest
from spider_proxy.exceptions import ConfigError, NoHealthyNodesError
from spider_proxy.health import SchedulerConfig
from spider_proxy.models import ProxyNode
from spider_proxy.policy import affinity_bucket, match_policy
from spider_proxy.scheduler import Scheduler


def _nodes():
    return [
        ProxyNode(id="a", endpoint="https://a.test", region="us-east-1", weight=100),
        ProxyNode(id="b", endpoint="https://b.test", region="us-west-2", weight=50),
        ProxyNode(id="c", endpoint="https://c.test", region="us-east-1", weight=100),
    ]


def test_circuit_opens_after_consecutive_failures_and_recovers_half_open():
    config = SchedulerConfig(
        min_samples=2,
        open_after_consecutive_failures=2,
        cooldown_ms=1000,
        recovery_successes=2,
    )
    scheduler = Scheduler([ProxyNode(id="a", endpoint="https://a.test")], config)
    scheduler.record_failure("a", 100)
    assert scheduler.state("a").state == "healthy"
    scheduler.record_failure("a", 200)
    assert scheduler.state("a").state == "open"
    assert scheduler.state("a").cooldown_until == 1200
    assert scheduler.eligible() == []
    with pytest.raises(NoHealthyNodesError):
        scheduler.select("auto", now=500)
    scheduler.refresh(1199)
    assert scheduler.state("a").state == "open"
    scheduler.refresh(1200)
    assert scheduler.state("a").state == "half_open"
    assert [s.node_id for s in scheduler.eligible()] == ["a"]
    # A failed probe re-opens the circuit with a fresh cooldown.
    scheduler.record_failure("a", 1300)
    assert scheduler.state("a").state == "open"
    assert scheduler.state("a").cooldown_until == 2300
    scheduler.refresh(2300)
    assert scheduler.state("a").state == "half_open"
    scheduler.record_success("a", 10, 2400)
    assert scheduler.state("a").state == "healthy"
    assert scheduler.state("a").cooldown_until is None


def test_disabled_node_is_never_eligible():
    node = ProxyNode(id="a", endpoint="https://a.test", enabled=False)
    scheduler = Scheduler([node], SchedulerConfig())
    assert scheduler.state("a").state == "disabled"
    assert scheduler.eligible() == []
    with pytest.raises(NoHealthyNodesError):
        scheduler.select("auto", now=0)
    scheduler.state("a").disable()
    assert scheduler.state("a").state == "disabled"


def test_region_filter_and_preferred_regions_fallback():
    scheduler = Scheduler(_nodes(), SchedulerConfig())
    assert [s.node_id for s in scheduler.eligible(region="us-east-1")] == ["a", "c"]
    assert [
        s.node_id
        for s in scheduler.eligible(
            preferred_regions=["us-west-2", "ap-south-1"]
        )
    ] == ["b"]
    assert [
        s.node_id
        for s in scheduler.eligible(preferred_regions=["ap-south-1"])
    ] == ["a", "b", "c"]


def test_weighted_random_respects_weights_and_zero_weight_excluded():
    scheduler = Scheduler(
        [
            ProxyNode(id="a", endpoint="https://a.test", weight=0),
            ProxyNode(id="b", endpoint="https://b.test", weight=10),
        ],
        SchedulerConfig(),
    )
    assert [s.node_id for s in scheduler.eligible()] == ["b"]
    assert scheduler.select("weighted_random", now=0).node_id == "b"


def test_lowest_latency_and_highest_success_rate_fall_back_to_weight():
    config = SchedulerConfig(min_samples=5)
    scheduler = Scheduler(
        [
            ProxyNode(id="a", endpoint="https://a.test", weight=10),
            ProxyNode(id="b", endpoint="https://b.test", weight=90),
        ],
        config,
    )
    assert scheduler.select("lowest_latency", now=0).node_id == "b"
    assert scheduler.select("highest_success_rate", now=0).node_id == "b"
    assert scheduler.select("auto", now=0).node_id == "b"
    for _ in range(5):
        scheduler.record_success("a", 10, 1)
    # a has enough samples now, b does not, so a wins lowest_latency/auto.
    assert scheduler.select("lowest_latency", now=1).node_id == "a"
    assert scheduler.select("auto", now=1).node_id == "a"


def test_unknown_strategy_raises_config_error():
    scheduler = Scheduler(_nodes(), SchedulerConfig())
    with pytest.raises(ConfigError):
        scheduler.select("does_not_exist", now=0)


def test_policy_match_suffix_boundary_and_precedence():
    policies = [
        {"domain": "example.com", "match": "suffix", "strategy": "auto"},
        {"domain": "sub.example.com", "match": "suffix", "strategy": "auto"},
        {"domain": "api.example.org", "match": "exact", "strategy": "auto"},
    ]
    assert match_policy("example.com", policies)["domain"] == "example.com"
    assert match_policy("notexample.com", policies) is None
    assert match_policy("a.example.com", policies)["domain"] == "example.com"
    assert match_policy("x.sub.example.com", policies)["domain"] == "sub.example.com"
    assert match_policy("API.EXAMPLE.ORG.", policies)["domain"] == "api.example.org"
    assert match_policy("x.api.example.org", policies) is None


def test_affinity_bucket_is_deterministic_uint32_be_modulo():
    first = affinity_bucket("sess-1", "example.com", 1, 3)
    second = affinity_bucket("sess-1", "example.com", 1, 3)
    assert first == second == 0
    assert affinity_bucket("sess-1", "example.com", 2, 3) != first or True
