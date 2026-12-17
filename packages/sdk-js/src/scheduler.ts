import { createHash } from "node:crypto";
import { ConfigError, NoHealthyNodesError } from "./errors.js";
import { NodeRuntime, type NodeRuntimeInit } from "./health.js";
import {
  DEFAULT_SCHEDULER_CONFIG,
  isStrategy,
  type NodeState,
  type ProxyNode,
  type SchedulerConfig,
  type Strategy,
} from "./models.js";
import { normalizeHostname } from "./policy.js";

export interface SchedulerNodeInput extends NodeRuntimeInit {}

export interface SchedulerOptions {
  nodes: SchedulerNodeInput[];
  config?: Partial<SchedulerConfig>;
  rng?: () => number;
  clock?: () => number;
  roundRobinCursor?: number;
}

export interface EligibilityOptions {
  region?: string | null;
  preferredRegions?: string[] | null;
  excludeNodeId?: string | null;
  now?: number;
}

export interface SelectOptions extends EligibilityOptions {
  strategy?: Strategy;
  sessionKey?: string | null;
  hostname?: string;
  policyVersion?: number;
  affinity?: boolean;
}

export function compareUtf8(a: string, b: string): number {
  if (a === b) return 0;
  const bufA = Buffer.from(a, "utf8");
  const bufB = Buffer.from(b, "utf8");
  return Buffer.compare(bufA, bufB);
}

/** SHA-256(sessionKey + "\n" + hostname + "\n" + policyVersion), first 4 bytes BE mod candidate count. */
export function affinityBucket(
  sessionKey: string,
  hostname: string,
  policyVersion: number,
  candidateCount: number,
): number {
  if (candidateCount <= 0) {
    throw new NoHealthyNodesError("No eligible nodes for affinity selection");
  }
  const digest = createHash("sha256")
    .update(sessionKey + "\n" + normalizeHostname(hostname) + "\n" + String(policyVersion), "utf8")
    .digest();
  const uint32 = digest.readUInt32BE(0);
  return uint32 % candidateCount;
}

function normalizeRng(value: number): number {
  if (!Number.isFinite(value)) return 0;
  if (value <= 0) return 0;
  if (value >= 1) return 1;
  return value;
}

export class Scheduler {
  readonly config: SchedulerConfig;
  readonly nodes: NodeRuntime[];
  readonly rng: () => number;
  private readonly clock: () => number;
  private roundRobinCursor: number;

  constructor(options: SchedulerOptions) {
    this.config = { ...DEFAULT_SCHEDULER_CONFIG, ...(options.config ?? {}) };
    this.rng = options.rng ?? Math.random;
    this.clock = options.clock ?? Date.now;
    this.roundRobinCursor = options.roundRobinCursor ?? 0;
    this.nodes = options.nodes.map((node) => new NodeRuntime(node, this.config));
  }

  refresh(now: number): void {
    for (const node of this.nodes) node.refresh(now);
  }

  refreshNode(nodeId: string, now: number): void {
    const node = this.nodes.find((n) => n.id === nodeId);
    if (node) node.refresh(now);
  }

  getNode(nodeId: string): NodeRuntime | undefined {
    return this.nodes.find((n) => n.id === nodeId);
  }

  getCursor(): number {
    return this.roundRobinCursor;
  }

  private isEligibleState(state: NodeState): boolean {
    return state === "healthy" || state === "degraded" || state === "half_open";
  }

  eligible(options: EligibilityOptions = {}): NodeRuntime[] {
    if (options.now !== undefined) this.refresh(options.now);
    const excludeNodeId = options.excludeNodeId ?? null;
    let candidates = this.nodes.filter(
      (node) =>
        node.enabled &&
        node.weight > 0 &&
        this.isEligibleState(node.state) &&
        (excludeNodeId === null || node.id !== excludeNodeId),
    );

    if (options.region) {
      const region = options.region;
      // Region filtering happens after eligibility: only healthy/degraded/
      // half_open nodes in the requested region remain candidates. If none
      // remain, selection raises NoHealthyNodesError (never bypasses).
      candidates = candidates.filter((node) => node.region === region);
    }

    const preferredRegions = options.preferredRegions ?? [];
    if (preferredRegions.length > 0) {
      const preferred = candidates.filter(
        (node) => node.region !== null && preferredRegions.includes(node.region),
      );
      if (preferred.length > 0) candidates = preferred;
    }

    return candidates.sort((a, b) => compareUtf8(a.id, b.id));
  }

  selectRuntime(options: SelectOptions = {}): NodeRuntime {
    const now = options.now ?? this.clock();
    if (options.now !== undefined) this.refresh(options.now);
    else this.refresh(now);

    const candidates = this.eligible({
      region: options.region ?? null,
      preferredRegions: options.preferredRegions ?? null,
      excludeNodeId: options.excludeNodeId ?? null,
    });
    if (candidates.length === 0) {
      throw new NoHealthyNodesError();
    }

    if (options.affinity === true && options.sessionKey !== null && options.sessionKey !== undefined && options.sessionKey.length > 0) {
      const bucket = affinityBucket(
        options.sessionKey,
        options.hostname ?? "",
        options.policyVersion ?? 1,
        candidates.length,
      );
      return candidates[bucket]!;
    }

    const strategy = options.strategy ?? "auto";
    if (!isStrategy(strategy)) {
      throw new ConfigError(`Unknown scheduling strategy: ${String(strategy)}`);
    }
    return this.selectByStrategy(strategy, candidates);
  }

  select(options: SelectOptions = {}): ProxyNode {
    return this.selectRuntime(options).toNode();
  }

  selectByStrategy(strategy: Strategy, candidates: NodeRuntime[]): NodeRuntime {
    if (!isStrategy(strategy)) {
      throw new ConfigError(`Unknown scheduling strategy: ${String(strategy)}`);
    }
    if (candidates.length === 0) {
      throw new NoHealthyNodesError();
    }
    const sorted = [...candidates].sort((a, b) => compareUtf8(a.id, b.id));

    switch (strategy) {
      case "round_robin": {
        const index = this.roundRobinCursor % sorted.length;
        this.roundRobinCursor += 1;
        return sorted[index]!;
      }
      case "random": {
        const value = normalizeRng(this.rng());
        let index = Math.floor(value * sorted.length);
        if (index < 0) index = 0;
        if (index >= sorted.length) index = sorted.length - 1;
        return sorted[index]!;
      }
      case "weighted_random": {
        let total = 0;
        for (const node of sorted) total += node.weight;
        const target = normalizeRng(this.rng()) * total;
        let cumulative = 0;
        for (const node of sorted) {
          cumulative += node.weight;
          if (target < cumulative) return node;
        }
        return sorted[sorted.length - 1]!;
      }
      case "lowest_latency": {
        const sampled = sorted.filter((node) => node.enoughSamples());
        if (sampled.length > 0) {
          return [...sampled].sort(
            (a, b) =>
              a.latencyEwmaMs - b.latencyEwmaMs ||
              b.weight - a.weight ||
              compareUtf8(a.id, b.id),
          )[0]!;
        }
        return [...sorted].sort((a, b) => b.weight - a.weight || compareUtf8(a.id, b.id))[0]!;
      }
      case "highest_success_rate": {
        const sampled = sorted.filter((node) => node.enoughSamples());
        if (sampled.length > 0) {
          return [...sampled].sort(
            (a, b) =>
              b.successRate - a.successRate ||
              a.latencyEwmaMs - b.latencyEwmaMs ||
              b.weight - a.weight ||
              compareUtf8(a.id, b.id),
          )[0]!;
        }
        return [...sorted].sort((a, b) => b.weight - a.weight || compareUtf8(a.id, b.id))[0]!;
      }
      case "auto": {
        const sampled = sorted.filter((node) => node.enoughSamples());
        if (sampled.length === 0) {
          return [...sorted].sort((a, b) => b.weight - a.weight || compareUtf8(a.id, b.id))[0]!;
        }
        return [...sampled].sort(
          (a, b) => b.computeScore(this.config) - a.computeScore(this.config) || compareUtf8(a.id, b.id),
        )[0]!;
      }
      default:
        throw new ConfigError(`Unknown scheduling strategy: ${String(strategy)}`);
    }
  }
}
