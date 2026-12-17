export interface RequestContext {
  requestId: string;
  startedAt: number;
  protocol: "v1" | "legacy" | "internal";
}

export function createRequestContext(requestId: string, protocol: "v1" | "legacy" | "internal" = "internal"): RequestContext {
  return { requestId, startedAt: Date.now(), protocol };
}

export function elapsedMs(ctx: RequestContext): number {
  return Math.max(0, Date.now() - ctx.startedAt);
}
