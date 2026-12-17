import assert from "node:assert/strict";
import { readJson, test } from "./harness.ts";
import {
  Scheduler,
  affinityBucket,
  matchPolicy,
  type SchedulerNodeInput,
  type Strategy,
} from "../src/index.ts";

const vectors = readJson("packages/protocol/test-vectors/scheduler.json").cases as any[];

function byId(cases: any[], id: string): any {
  const found = cases.find((c) => c.id === id);
  assert.ok(found, "missing scheduler vector " + id);
  return found;
}

function makeScheduler(
  vector: any,
  options: { rngValues?: number[]; strategy?: Strategy; config?: any } = {},
): Scheduler {
  let rngIndex = 0;
  const values = options.rngValues ?? [];
  const rng = (): number => {
    if (values.length === 0) return 0;
    const value = values[rngIndex % values.length]!;
    rngIndex += 1;
    return value;
  };
  return new Scheduler({
    nodes: vector.nodes as SchedulerNodeInput[],
    config: options.config ?? {},
    rng,
  });
}

test("scheduler: round_robin advances cursor across selections (scheduler-001)", () => {
  const v = byId(vectors, "scheduler-001");
  const scheduler = makeScheduler(v);
  const picked: string[] = [];
  for (let i = 0; i < v.expected.length; i += 1) {
    picked.push(scheduler.select({ strategy: "round_robin", now: 1000 }).id);
  }
  assert.deepEqual(picked, v.expected);
});

test("scheduler: random eligible excludes disabled nodes (scheduler-002)", () => {
  const v = byId(vectors, "scheduler-002");
  const scheduler = makeScheduler(v);
  const eligible = scheduler.eligible({}).map((node) => node.id);
  assert.deepEqual(eligible, v.expectedEligible);
  for (const rng of [0, 0.49, 0.5, 0.99, 1]) {
    const s = new Scheduler({ nodes: v.nodes, rng: () => rng });
    const picked = s.select({ strategy: "random", now: 1000 }).id;
    assert.ok(v.expectedEligible.includes(picked));
  }
});

test("scheduler: weighted_random obeys weight/total probability (scheduler-003)", () => {
  const v = byId(vectors, "scheduler-003");
  const nodes = v.nodes as SchedulerNodeInput[];
  const total = nodes.reduce((sum, node) => sum + (node.weight ?? 100), 0);
  for (const node of nodes) {
    const expectedProbability = (node.weight ?? 100) / total;
    assert.ok(Math.abs(expectedProbability - v.expectedProbabilities[node.id]) < 1e-12);
  }
  const s = new Scheduler({ nodes, rng: () => 0.25 });
  assert.equal(s.select({ strategy: "weighted_random", now: 1000 }).id, "b");
  const s2 = new Scheduler({ nodes, rng: () => 0.249 });
  assert.equal(s2.select({ strategy: "weighted_random", now: 1000 }).id, "a");
  const s3 = new Scheduler({ nodes, rng: () => 0.749 });
  assert.equal(s3.select({ strategy: "weighted_random", now: 1000 }).id, "b");
});

test("scheduler: weighted_random uses rngValues sequentially (scheduler-004)", () => {
  const v = byId(vectors, "scheduler-004");
  const scheduler = makeScheduler(v, { rngValues: v.rngValues });
  const picked: string[] = [];
  for (let i = 0; i < v.rngValues.length; i += 1) {
    picked.push(scheduler.select({ strategy: v.strategy, now: 1000 }).id);
  }
  assert.deepEqual(picked, v.expected);
});

test("scheduler: session affinity selects deterministic bucket (scheduler-005)", () => {
  const v = byId(vectors, "scheduler-005");
  const bucket = affinityBucket(v.sessionKey, v.domain, v.policyVersion, 3);
  assert.equal(bucket, v.expectedBucket);
  const scheduler = makeScheduler(v);
  const chosen = scheduler.select({
    strategy: v.strategy,
    sessionKey: v.sessionKey,
    hostname: v.domain,
    policyVersion: v.policyVersion,
    affinity: true,
    now: 1000,
  });
  assert.equal(chosen.id, v.expected);
  // Repeated requests stay pinned to the same node.
  for (let i = 0; i < 5; i += 1) {
    assert.equal(
      scheduler.select({
        strategy: v.strategy,
        sessionKey: v.sessionKey,
        hostname: v.domain,
        policyVersion: v.policyVersion,
        affinity: true,
        now: 1000,
      }).id,
      v.expected,
    );
  }
});

test("scheduler: affinity remaps when mapped node becomes ineligible (scheduler-006)", () => {
  const v = byId(vectors, "scheduler-006");
  const scheduler = makeScheduler(v);
  const eligible = scheduler.eligible({}).map((node) => node.id);
  assert.deepEqual(eligible, ["a", "c"]);
  const bucket = affinityBucket(v.sessionKey, v.domain, v.policyVersion, eligible.length);
  assert.equal(bucket, v.expectedBucket);
  const chosen = scheduler.select({
    strategy: v.strategy,
    sessionKey: v.sessionKey,
    hostname: v.domain,
    policyVersion: v.policyVersion,
    affinity: true,
    now: 1000,
  });
  assert.equal(chosen.id, v.expected);
});

test("scheduler: policy_match applies suffix boundaries and precedence (scheduler-007)", () => {
  const v = byId(vectors, "scheduler-007");
  for (const entry of v.cases as Array<{ hostname: string; expected: string | null }>) {
    const matched = matchPolicy(v.policies, entry.hostname);
    assert.equal(matched ? matched.domain : null, entry.expected, "hostname " + entry.hostname);
  }
});

test("scheduler: health state machine follows health-state.md steps and final metrics (scheduler-008)", () => {
  const v = byId(vectors, "scheduler-008");
  const scheduler = new Scheduler({
    nodes: [{ id: "n1", enabled: true }],
    config: v.config,
  });
  const node = scheduler.nodes[0]!;
  for (let i = 0; i < v.steps.length; i += 1) {
    const step = v.steps[i];
    if (step.op === "success") {
      node.recordSuccess(step.latencyMs, step.now);
    } else if (step.op === "failure") {
      node.recordFailure(step.now);
    } else if (step.op === "refresh") {
      node.refresh(step.now);
    } else {
      throw new Error("Unknown health step op: " + String(step.op));
    }
    assert.equal(node.state, step.expectedState, "state after step " + String(i + 1));
  }
  const metrics = node.snapshot();
  assert.equal(metrics.requests, v.finalMetrics.requests);
  assert.equal(metrics.successes, v.finalMetrics.successes);
  assert.equal(metrics.failures, v.finalMetrics.failures);
  assert.equal(metrics.consecutiveFailures, v.finalMetrics.consecutiveFailures);
  assert.equal(metrics.consecutiveSuccesses, v.finalMetrics.consecutiveSuccesses);
  assert.equal(metrics.state, v.finalMetrics.state);
  assert.ok(
    Math.abs(metrics.latencyEwmaMs - v.finalMetrics.latencyEwmaMs) < 1e-6,
    "latencyEwmaMs " + String(metrics.latencyEwmaMs),
  );
  assert.ok(
    Math.abs(metrics.successRate - v.finalMetrics.successRate) < 1e-9,
    "successRate " + String(metrics.successRate),
  );
});

test("scheduler: scoring formula and strategies match scheduler-009", () => {
  const v = byId(vectors, "scheduler-009");
  const scheduler = new Scheduler({ nodes: v.nodes, config: v.config });
  for (const node of scheduler.nodes) {
    const expectedScore = v.expectedScores[node.id];
    const score = node.computeScore(scheduler.config);
    assert.ok(Math.abs(score - expectedScore) < 1e-9, node.id + " score " + String(score));
  }
  assert.deepEqual(
    scheduler.eligible({}).map((node) => node.id),
    v.expectedEligible,
  );
  assert.equal(scheduler.select({ strategy: "auto", now: 1000 }).id, v.expectedAuto);
  assert.equal(scheduler.select({ strategy: "lowest_latency", now: 1000 }).id, v.expectedLowestLatency);
  assert.equal(
    scheduler.select({ strategy: "highest_success_rate", now: 1000 }).id,
    v.expectedHighestSuccessRate,
  );
});

test("scheduler: eligibility refresh/region/preferredRegions match scheduler-010", () => {
  const v = byId(vectors, "scheduler-010");
  for (const requestCase of v.requestCases as Array<{
    region: string | null;
    preferredRegions: string[];
    expected: string[];
  }>) {
    const scheduler = new Scheduler({ nodes: v.nodes });
    for (const node of v.nodes as Array<{ id: string; now: number }>) {
      scheduler.refreshNode(node.id, node.now);
    }
    const eligible = scheduler
      .eligible({ region: requestCase.region, preferredRegions: requestCase.preferredRegions })
      .map((node) => node.id);
    assert.deepEqual(
      eligible,
      requestCase.expected,
      "region=" + String(requestCase.region) + " preferred=" + JSON.stringify(requestCase.preferredRegions),
    );
  }
});

test("scheduler: lowest_latency respects minSamples and ties (scheduler-011)", () => {
  const v = byId(vectors, "scheduler-011");
  const scheduler = new Scheduler({ nodes: v.nodes, config: { minSamples: v.minSamples } });
  assert.equal(scheduler.select({ strategy: "lowest_latency", now: 1000 }).id, v.expected);
});
