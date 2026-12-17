import type { Agent } from "undici";
import { createPinnedAgent } from "../security/pinned-connection";
import type { ResolvedAddress } from "../security/dns-resolver";

/**
 * Creates short-lived pinned dispatchers. Each dispatcher is bound to the
 * validated address list for one proxy hop and is closed once the response has
 * been fully consumed, so no cross-request connection state is kept.
 */
export class DispatcherPool {
  private open = new Set<Agent>();

  create(addresses: ResolvedAddress[]): Agent {
    const agent = createPinnedAgent(addresses);
    this.open.add(agent);
    return agent;
  }

  async release(agent: Agent): Promise<void> {
    this.open.delete(agent);
    try {
      await agent.close();
    } catch {
      // best-effort cleanup
    }
  }

  async closeAll(): Promise<void> {
    const agents = [...this.open];
    this.open.clear();
    await Promise.all(agents.map((a) => a.close().catch(() => {})));
  }
}
