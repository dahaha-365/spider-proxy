import type { GatewayConfig } from "../config/env";
import { GatewayError } from "../core/error-mapper";
import type { NormalizedProxyRequest } from "../core/request-normalizer";
import type { KeyProvider } from "../auth/key-provider";
import { buildLegacyProxyRequest, isLegacyRequest } from "./legacy-adapter";
import { parseV1ProxyRequest } from "./protocol-v1";

export interface RouteInput {
  method: string;
  path: string;
  headers: Record<string, string | undefined>;
  rawBody: Buffer;
  nowSeconds: number;
  config: GatewayConfig;
  keyProvider: KeyProvider;
}

export interface RouteResult {
  request: NormalizedProxyRequest;
  protocol: "v1" | "legacy";
}

export function routeProxyRequest(input: RouteInput): RouteResult {
  if (isLegacyRequest(input.headers)) {
    if (!input.config.legacyEnabled) {
      throw new GatewayError("LEGACY_DISABLED", "Legacy protocol is disabled");
    }
    return {
      request: buildLegacyProxyRequest({
        headers: input.headers,
        method: input.method,
        rawBody: input.rawBody,
        config: input.config,
      }),
      protocol: "legacy",
    };
  }
  return {
    request: parseV1ProxyRequest({
      headers: input.headers,
      rawBody: input.rawBody,
      method: input.method,
      path: input.path,
      nowSeconds: input.nowSeconds,
      config: input.config,
      keyProvider: input.keyProvider,
    }),
    protocol: "v1",
  };
}
