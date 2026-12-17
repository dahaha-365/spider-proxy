import { decodeBase64Strict } from "../utils/base64";
import { normalizeProxyRequest, type NormalizedProxyRequest } from "../core/request-normalizer";
import { GatewayError } from "../core/error-mapper";
import { limitsFromConfig } from "../core/proxy-engine";
import type { GatewayConfig } from "../config/env";
import { verifyV1Auth } from "../auth/hmac";
import type { KeyProvider } from "../auth/key-provider";

export interface V1ProtocolInput {
  headers: Record<string, string | undefined>;
  rawBody: Buffer;
  method: string;
  path: string;
  nowSeconds: number;
  config: GatewayConfig;
  keyProvider: KeyProvider;
}

export function parseV1ProxyRequest(input: V1ProtocolInput): NormalizedProxyRequest {
  const { config } = input;

  // Hard upper bound on the serialized Lambda request payload (base64 expansion
  // included), before expensive JSON parsing.
  if (input.rawBody.byteLength > config.maxRequestBytes * 2 + 65_536) {
    throw new GatewayError("REQUEST_TOO_LARGE", "Request exceeds maximum allowed size");
  }
  if (input.rawBody.byteLength === 0) {
    // Still authenticate first so unsigned probes cannot distinguish errors.
    verifyV1Auth({
      headers: input.headers,
      rawBody: input.rawBody,
      method: input.method,
      path: input.path,
      nowSeconds: input.nowSeconds,
      skewSeconds: config.timestampSkewSeconds,
      keyProvider: input.keyProvider,
    });
    throw new GatewayError("INVALID_REQUEST", "Request body must be valid JSON");
  }

  verifyV1Auth({
    headers: input.headers,
    rawBody: input.rawBody,
    method: input.method,
    path: input.path,
    nowSeconds: input.nowSeconds,
    skewSeconds: config.timestampSkewSeconds,
    keyProvider: input.keyProvider,
  });

  let parsed: unknown;
  try {
    parsed = JSON.parse(input.rawBody.toString("utf8"));
  } catch {
    throw new GatewayError("INVALID_REQUEST", "Request body must be valid JSON");
  }
  return normalizeProxyRequest(parsed, limitsFromConfig(config));
}

export { decodeBase64Strict };
