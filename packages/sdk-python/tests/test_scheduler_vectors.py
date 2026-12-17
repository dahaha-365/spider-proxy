from __future__ import annotations

import json
import math

from conftest import VECTORS_DIR
from spider_proxy.health import NodeHealthState, SchedulerConfig
from spider_proxy.models import ProxyNode
from spider_proxy.policy import affinity_bucket, match_policy
from spider_proxy.scheduler import Scheduler


def _pnode(node: dict) -> ProxyNode:
    return ProxyNode.from_dict(
        {
            "id": node["id"],
            "endpoint": "https://node.test",
            "region": node.get("region"),
            "enabled": node.get("enabled", True),
            "weight": node.get("weight", 100),
        }
    )


def _node_metrics(node: dict):
    if "metrics" in node:
        return node["metrics"]
    if "requests" in node or "successes" in node:
        return {
            k: v
            for k, v in node.items()
            if k not in ("id", "region", "endpoint", "enabled", "weight")
        }
    return None


def _make_scheduler(case: dict, rng=None) -> Scheduler:
    cfg_dict = dict(case.get("config") or {})
    if "minSamples" in case:
        cfg_dict["minSamples"] = case["minSamples"]
    config = SchedulerConfig.from_dict(cfg_dict)
    nodes = case.get("nodes", [])
    if any(_node_metrics(node) is not None for node in nodes):
        states = [
            NodeHealthState.from_metrics(_pnode(node), config, _node_metrics(node) or {})
            for node in nodes
        ]
        return Scheduler.from_states(states, config, rng=rng)
    return Scheduler([_pnode(node) for node in nodes], config, rng=rng)


def _all_cases():
    data = json.loads((VECTORS_DIR / "scheduler.json").read_text(encoding="utf-8"))
    return data["cases"]


def test_round_robin_sequence():
    case = next(c for c in _all_cases() if c["id"] == "scheduler-001")
    scheduler = _make_scheduler(case)
    got = [
        scheduler.select(case["strategy"], now=None).node_id
        for _ in range(len(case["expected"]))
    ]
    assert got == case["expected"]


def test_random_eligible_nodes():
    case = next(c for c in _all_cases() if c["id"] == "scheduler-002")
    scheduler = _make_scheduler(case)
    assert [state.node_id for state in scheduler.eligible()] == case["expectedEligible"]
    # RNG picks only eligible nodes and clamps indexes.
    scheduler = _make_scheduler(case, rng=lambda: 0.999999)
    assert scheduler.select(case["strategy"], now=None).node_id == "c"


def test_weighted_random_probabilities():
    case = next(c for c in _all_cases() if c["id"] == "scheduler-003")
    scheduler = _make_scheduler(case)
    total = 10000
    counter = {"i": 0}

    def rng():
        value = (counter["i"] + 0.5) / total
        counter["i"] += 1
        return value

    scheduler = _make_scheduler(case, rng=rng)
    counts = {node["id"]: 0 for node in case["nodes"]}
    for _ in range(total):
        counts[scheduler.select(case["strategy"], now=None).node_id] += 1
    for node_id, expected_probability in case["expectedProbabilities"].items():
        assert abs(counts[node_id] / total - expected_probability) < 0.01


def test_selection_vectors_use_sequential_rng_values():
    for case in _all_cases():
        if case.get("kind") != "selection":
            continue
        if "rngValues" in case:
            values = list(case["rngValues"])
            iterator = iter(values)
            scheduler = _make_scheduler(case, rng=lambda it=iterator: next(it))
            got = [
                scheduler.select(case["strategy"], now=None).node_id for _ in values
            ]
            assert got == case["expected"], case["id"]
        else:
            scheduler = _make_scheduler(case)
            got = scheduler.select(case["strategy"], now=None).node_id
            assert got == case["expected"], case["id"]


def test_affinity_vectors():
    for case in _all_cases():
        if case.get("kind") not in ("affinity", "affinity_remap"):
            continue
        scheduler = _make_scheduler(case)
        chosen = scheduler.select(
            case["strategy"],
            session_key=case["sessionKey"],
            affinity=True,
            domain=case["domain"],
            policy_version=case["policyVersion"],
            now=None,
        )
        assert chosen.node_id == case["expected"], case["id"]
        candidates = scheduler.eligible()
        assert (
            affinity_bucket(
                case["sessionKey"],
                case["domain"],
                case["policyVersion"],
                len(candidates),
            )
            == case["expectedBucket"]
        )


def test_policy_match_vectors():
    for case in _all_cases():
        if case.get("kind") != "policy_match":
            continue
        for sub in case["cases"]:
            matched = match_policy(sub["hostname"], case["policies"])
            assert (matched["domain"] if matched else None) == sub["expected"], sub


def test_health_state_machine_vector():
    for case in _all_cases():
        if case.get("kind") != "health":
            continue
        config = SchedulerConfig.from_dict(case["config"])
        state = NodeHealthState(_pnode({"id": "node"}), config)
        scheduler = Scheduler.from_states([state], config)
        for step in case["steps"]:
            op = step["op"]
            if op == "success":
                scheduler.record_success("node", step["latencyMs"], step["now"])
            elif op == "failure":
                scheduler.record_failure("node", step["now"])
            elif op == "refresh":
                scheduler.refresh(step["now"])
            else:
                raise AssertionError(f"unknown op {op}")
            assert scheduler.state("node").state == step["expectedState"], step
        metrics = scheduler.health()[0]
        expected = case["finalMetrics"]
        assert metrics.requests == expected["requests"]
        assert metrics.successes == expected["successes"]
        assert metrics.failures == expected["failures"]
        assert metrics.consecutive_failures == expected["consecutiveFailures"]
        assert metrics.consecutive_successes == expected["consecutiveSuccesses"]
        assert metrics.state == expected["state"]
        assert math.isclose(
            metrics.latency_ewma_ms, expected["latencyEwmaMs"], rel_tol=1e-9, abs_tol=1e-6
        )
        assert math.isclose(
            metrics.success_rate, expected["successRate"], rel_tol=1e-9, abs_tol=1e-9
        )


def test_scoring_vector():
    for case in _all_cases():
        if case.get("kind") != "scoring":
            continue
        scheduler = _make_scheduler(case)
        for node_id, expected_score in case["expectedScores"].items():
            assert abs(scheduler.state(node_id).score() - expected_score) <= 1e-9
        assert scheduler.select("auto", now=None).node_id == case["expectedAuto"]
        assert (
            scheduler.select("lowest_latency", now=None).node_id
            == case["expectedLowestLatency"]
        )
        assert (
            scheduler.select("highest_success_rate", now=None).node_id
            == case["expectedHighestSuccessRate"]
        )
        assert [s.node_id for s in scheduler.eligible()] == case["expectedEligible"]


def test_eligibility_vector():
    for case in _all_cases():
        if case.get("kind") != "eligibility":
            continue
        config = SchedulerConfig()
        states = []
        for node in case["nodes"]:
            state = NodeHealthState(_pnode(node), config)
            if node.get("state") is not None:
                state.state = node["state"]
            if node.get("cooldownUntil") is not None:
                state.cooldown_until = int(node["cooldownUntil"])
            states.append(state)
        scheduler = Scheduler.from_states(states, config)
        for node in case["nodes"]:
            scheduler.state(node["id"]).refresh(node.get("now", 0))
        for request_case in case["requestCases"]:
            got = [
                state.node_id
                for state in scheduler.eligible(
                    region=request_case["region"],
                    preferred_regions=request_case["preferredRegions"],
                )
            ]
            assert got == request_case["expected"], request_case


def test_all_vector_cases_processed():
    cases = _all_cases()
    handled_ids = {
        "scheduler-001",
        "scheduler-002",
        "scheduler-003",
        "scheduler-004",
        "scheduler-005",
        "scheduler-006",
        "scheduler-007",
        "scheduler-008",
        "scheduler-009",
        "scheduler-010",
        "scheduler-011",
    }
    assert {case["id"] for case in cases} == handled_ids
