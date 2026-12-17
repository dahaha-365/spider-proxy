import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  Scheduler,
  affinityBucket,
  matchPolicy,
  type SchedulerNodeInput,
} from "../../../packages/sdk-js/src/index.ts";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const cases = JSON.parse(
  readFileSync(resolve(repoRoot, "packages/protocol/test-vectors/scheduler.json"), "utf8"),
).cases as any[];
const byId = (id: string): any => {
  const found = cases.find((c) => c.id === id);
  assert.ok(found, "missing vector " + id);
  return found;
};

let checks = 0;

// scheduler-001 round_robin
{
  const v = byId("scheduler-001");
  const scheduler = new Scheduler({ nodes: v.nodes as SchedulerNodeInput[] });
  const picked = v.expected.map(() => scheduler.select({ strategy: v.strategy, now: 1000 }).id);
  assert.deepEqual(picked, v.expected);
  checks += 1;
}
// scheduler-002 eligible
{
  const v = byId("scheduler-002");
  const scheduler = new Scheduler({ nodes: v.nodes as SchedulerNodeInput[] });
  assert.deepEqual(scheduler.eligible({}).map((n) => n.id), v.expectedEligible);
  checks += 1;
}
// scheduler-003 weighted_random probability boundaries
{
  const v = byId("scheduler-003");
  const total = v.nodes.reduce((s: number, n: any) => s + (n.weight ?? 100), 0);
  for (const node of v.nodes) {
    assert.ok(Math.abs((node.weight ?? 100) / total - v.expectedProbabilities[node.id]) < 1e-12);
  }
  assert.equal(
    new Scheduler({ nodes: v.nodes, rng: () => 0.249 }).select({ strategy: "weighted_random", now: 1000 }).id,
    "a",
  );
  assert.equal(
    new Scheduler({ nodes: v.nodes, rng: () => 0.25 }).select({ strategy: "weighted_random", now: 1000 }).id,
    "b",
  );
  checks += 1;
}
// scheduler-004 sequential rngValues
{
  const v = byId("scheduler-004");
  let i = 0;
  const scheduler = new Scheduler({ nodes: v.nodes, rng: () => v.rngValues[i++ % v.rngValues.length] });
  const picked = v.rngValues.map(() => scheduler.select({ strategy: v.strategy, now: 1000 }).id);
  assert.deepEqual(picked, v.expected);
  checks += 1;
}
// scheduler-005 / 006 affinity
for (const id of ["scheduler-005", "scheduler-006"]) {
  const v = byId(id);
  const scheduler = new Scheduler({ nodes: v.nodes as SchedulerNodeInput[] });
  const eligible = scheduler.eligible({}).map((n) => n.id);
  assert.equal(affinityBucket(v.sessionKey, v.domain, v.policyVersion, eligible.length), v.expectedBucket);
  const chosen = scheduler.select({
    strategy: v.strategy,
    sessionKey: v.sessionKey,
    hostname: v.domain,
    policyVersion: v.policyVersion,
    affinity: true,
    now: 1000,
  });
  assert.equal(chosen.id, v.expected);
  checks += 1;
}
// scheduler-007 policy_match
{
  const v = byId("scheduler-007");
  for (const entry of v.cases as Array<{ hostname: string; expected: string | null }>) {
    const matched = matchPolicy(v.policies, entry.hostname);
    assert.equal(matched ? matched.domain : null, entry.expected, entry.hostname);
    checks += 1;
  }
}
// scheduler-008 health state machine
{
  const v = byId("scheduler-008");
  const node = new Scheduler({ nodes: [{ id: "n", enabled: true }], config: v.config }).nodes[0]!;
  for (const step of v.steps as any[]) {
    if (step.op === "success") node.recordSuccess(step.latencyMs, step.now);
    else if (step.op === "failure") node.recordFailure(step.now);
    else node.refresh(step.now);
    assert.equal(node.state, step.expectedState);
    checks += 1;
  }
  const snapshot = node.snapshot();
  for (const key of [
    "requests",
    "successes",
    "failures",
    "consecutiveFailures",
    "consecutiveSuccesses",
    "state",
  ] as const) {
    assert.equal(snapshot[key], v.finalMetrics[key], "finalMetrics." + key);
    checks += 1;
  }
  assert.ok(Math.abs(snapshot.latencyEwmaMs - v.finalMetrics.latencyEwmaMs) < 1e-6);
  assert.ok(Math.abs(snapshot.successRate - v.finalMetrics.successRate) < 1e-9);
  checks += 2;
}
// scheduler-009 scoring / strategies
{
  const v = byId("scheduler-009");
  const scheduler = new Scheduler({ nodes: v.nodes, config: v.config });
  for (const node of scheduler.nodes) {
    assert.ok(Math.abs(node.computeScore(scheduler.config) - v.expectedScores[node.id]) < 1e-9);
    checks += 1;
  }
  assert.deepEqual(scheduler.eligible({}).map((n) => n.id), v.expectedEligible);
  assert.equal(scheduler.select({ strategy: "auto", now: 1000 }).id, v.expectedAuto);
  assert.equal(scheduler.select({ strategy: "lowest_latency", now: 1000 }).id, v.expectedLowestLatency);
  assert.equal(scheduler.select({ strategy: "highest_success_rate", now: 1000 }).id, v.expectedHighestSuccessRate);
  checks += 4;
}
// scheduler-010 eligibility
{
  const v = byId("scheduler-010");
  for (const requestCase of v.requestCases as Array<{ region: string | null; preferredRegions: string[]; expected: string[] }>) {
    const scheduler = new Scheduler({ nodes: v.nodes });
    for (const node of v.nodes as Array<{ id: string; now: number }>) scheduler.refreshNode(node.id, node.now);
    assert.deepEqual(
      scheduler
        .eligible({ region: requestCase.region, preferredRegions: requestCase.preferredRegions })
        .map((n) => n.id),
      requestCase.expected,
    );
    checks += 1;
  }
}
// scheduler-011 lowest_latency minSamples/ties
{
  const v = byId("scheduler-011");
  const scheduler = new Scheduler({ nodes: v.nodes, config: { minSamples: v.minSamples } });
  assert.equal(scheduler.select({ strategy: "lowest_latency", now: 1000 }).id, v.expected);
  checks += 1;
}
console.log("contract scheduler (js): " + String(checks) + " checks passed across " + String(cases.length) + " vectors");
