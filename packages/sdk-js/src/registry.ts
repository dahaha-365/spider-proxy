import { NodeRuntime } from "./health.js";
import type { NodeHealth, ProxyNode, SchedulerConfig } from "./models.js";
import { Scheduler, type SchedulerNodeInput, type SelectOptions } from "./scheduler.js";

export interface NodeRegistryOptions {
  nodes: SchedulerNodeInput[];
  scheduler?: Partial<SchedulerConfig>;
  rng?: () => number;
  clock?: () => number;
}

/** Owns in-memory node runtimes, health state and the scheduler for one client. */
export class NodeRegistry {
  readonly scheduler: Scheduler;

  constructor(options: NodeRegistryOptions) {
    this.scheduler = new Scheduler({
      nodes: options.nodes,
      config: options.scheduler,
      rng: options.rng,
      clock: options.clock,
    });
  }

  nodes(): ProxyNode[] {
    return this.scheduler.nodes.map((node) => node.toNode());
  }

  health(): NodeHealth[] {
    return this.scheduler.nodes.map((node) => node.snapshot());
  }

  select(options: SelectOptions): NodeRuntime {
    return this.scheduler.selectRuntime(options);
  }

  find(nodeId: string): NodeRuntime | undefined {
    return this.scheduler.getNode(nodeId);
  }

  refresh(now: number): void {
    this.scheduler.refresh(now);
  }
}
