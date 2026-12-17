"""Contract test: unified node scheduling against shared scheduler vectors."""

from __future__ import annotations

import json
import math
import pathlib

from spider_proxy.health import NodeHealthState, SchedulerConfig
from spider_proxy.models import ProxyNode
from spider_proxy.policy import affinity_bucket, match_policy
from spider_proxy.scheduler import Scheduler

ROOT = pathlib.Path(__file__).resolve().parents[3]
VECTORS = ROOT / "packages" / "protocol" / "test-vectors" / "scheduler.json"


def _pnode(node):
    return ProxyNode.from_dict(
        {
            "id": node["id"],
            "endpoint": "https://node.test",
            "region": node.get("region"),
            "enabled": node.get("enabled", True),
            "weight": node.get("weight", 100),
        }
    )


def _metrics(node):
    if "metrics" in node:
        return node["metrics"]
    if "requests" in node or "successes" in node:
        return {
            key: value
            for key, value in node.items()
            if key not in ("id", "region", "endpoint", "enabled", "weight")
        }
    return None


def _scheduler(case, rng=None):
    cfg_dict = dict(case.get("config") or {})
    if "minSamples" in case:
        cfg_dict["minSamples"] = case["minSamples"]
    config = SchedulerConfig.from_dict(cfg_dict)
    nodes = case.get("nodes", [])
    if any(_metrics(node) is not None for node in nodes):
        states = [
            NodeHealthState.from_metrics(_pnode(node), config, _metrics(node) or {})
            for node in nodes
        ]
        return Scheduler.from_states(states, config, rng=rng)
    return Scheduler([_pnode(node) for node in nodes], config, rng=rng)


def test_scheduler_vectors():
    cases = json.loads(VECTORS.read_text(encoding="utf-8"))["cases"]
    for case in cases:
        case_id = case["id"]
        kind = case.get("kind")

        if case_id == "scheduler-001":
            scheduler = _scheduler(case)
            got = [
                scheduler.select(case["strategy"], now=None).node_id
                for _ in case["expected"]
            ]
            assert got == case["expected"], case_id
        elif case_id == "scheduler-002":
            scheduler = _scheduler(case)
            assert [s.node_id for s in scheduler.eligible()] == case["expectedEligible"]
        elif case_id == "scheduler-003":
            scheduler = _scheduler(case)
            total = 10000
            counter = {"i": 0}

            def rng():
                value = (counter["i"] + 0.5) / total
                counter["i"] += 1
                return value

            scheduler._rng = rng
            counts = {node["id"]: 0 for node in case["nodes"]}
            for _ in range(total):
                counts[scheduler.select(case["strategy"], now=None).node_id] += 1
            for node_id, probability in case["expectedProbabilities"].items():
                assert abs(counts[node_id] / total - probability) < 0.01, case_id
        elif kind == "selection":
            if "rngValues" in case:
                values = list(case["rngValues"])
                iterator = iter(values)
                scheduler = _scheduler(case, rng=lambda: next(iterator))
                got = [
                    scheduler.select(case["strategy"], now=None).node_id
                    for _ in values
                ]
                assert got == case["expected"], case_id
            else:
                scheduler = _scheduler(case)
                got = scheduler.select(case["strategy"], now=None).node_id
                assert got == case["expected"], case_id
        elif kind in ("affinity", "affinity_remap"):
            scheduler = _scheduler(case)
            chosen = scheduler.select(
                case["strategy"],
                session_key=case["sessionKey"],
                affinity=True,
                domain=case["domain"],
                policy_version=case["policyVersion"],
                now=None,
            )
            assert chosen.node_id == case["expected"], case_id
            assert (
                affinity_bucket(
                    case["sessionKey"],
                    case["domain"],
                    case["policyVersion"],
                    len(scheduler.eligible()),
                )
                == case["expectedBucket"]
            ), case_id
        elif kind == "policy_match":
            for sub in case["cases"]:
                matched = match_policy(sub["hostname"], case["policies"])
                got = matched["domain"] if matched else None
                assert got == sub["expected"], (case_id, sub)
        elif kind == "health":
            config = SchedulerConfig.from_dict(case["config"])
            state = NodeHealthState(_pnode({"id": "node"}), config)
            scheduler = Scheduler.from_states([state], config)
            for step in case["steps"]:
                if step["op"] == "success":
                    scheduler.record_success("node", step["latencyMs"], step["now"])
                elif step["op"] == "failure":
                    scheduler.record_failure("node", step["now"])
                elif step["op"] == "refresh":
                    scheduler.refresh(step["now"])
                else:
                    raise AssertionError(step)
                assert scheduler.state("node").state == step["expectedState"], (
                    case_id,
                    step,
                )
            metrics = scheduler.health()[0]
            expected = case["finalMetrics"]
            assert metrics.requests == expected["requests"], case_id
            assert metrics.successes == expected["successes"], case_id
            assert metrics.failures == expected["failures"], case_id
            assert metrics.consecutive_failures == expected["consecutiveFailures"], case_id
            assert metrics.consecutive_successes == expected["consecutiveSuccesses"], case_id
            assert metrics.state == expected["state"], case_id
            assert math.isclose(
                metrics.latency_ewma_ms,
                expected["latencyEwmaMs"],
                rel_tol=1e-9,
                abs_tol=1e-6,
            ), case_id
            assert math.isclose(
                metrics.success_rate,
                expected["successRate"],
                rel_tol=1e-9,
                abs_tol=1e-9,
            ), case_id
        elif kind == "scoring":
            scheduler = _scheduler(case)
            for node_id, score in case["expectedScores"].items():
                assert abs(scheduler.state(node_id).score() - score) <= 1e-9, (
                    case_id,
                    node_id,
                )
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
        elif kind == "eligibility":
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
                assert got == request_case["expected"], (case_id, request_case)
        else:
            raise AssertionError(f"Unhandled scheduler vector: {case_id}")
