import { capabilitiesPayload } from "./capabilities";
import { loadConfig, type GatewayConfig } from "./config/env";
import { errorResponse, GatewayError } from "./core/error-mapper";
import { normalizeTargetResponse, type LambdaProxyResponse } from "./core/response-normalizer";
import { ProxyEngine } from "./core/proxy-engine";
import { healthPayload } from "./health";
import type { Logger } from "./observability/logger";
import { createLogger, silentLogger } from "./observability/logger";
import { InMemoryMetrics } from "./observability/metrics";
import { routeProxyRequest } from "./protocols/protocol-router";
import { isLegacyRequest } from "./protocols/legacy-adapter";
import type { KeyProvider } from "./auth/key-provider";
import { StaticKeyProvider } from "./auth/key-provider";
import type { Transport } from "./transport/undici-client";
import type { DnsResolver } from "./security/dns-resolver";
import { decodeBase64Strict } from "./utils/base64";
import { newRequestId } from "./utils/crypto";

export interface HttpApiEvent {
  version?: string;
  rawPath?: string;
  path?: string;
  httpMethod?: string;
  headers?: Record<string, string | undefined>;
  cookies?: string[];
  body?: string | null;
  isBase64Encoded?: boolean;
  requestContext?: {
    requestId?: string;
    http?: { method?: string; path?: string };
  };
}

export interface ParsedHttpEvent {
  method: string;
  path: string;
  headers: Record<string, string | undefined>;
  body: string | null;
  isBase64Encoded: boolean;
}

export function parseHttpEvent(input: unknown): ParsedHttpEvent {
  let event: HttpApiEvent;
  if (typeof input === "string") {
    try {
      event = JSON.parse(input) as HttpApiEvent;
    } catch {
      throw new GatewayError("INVALID_REQUEST", "Malformed event");
    }
  } else if (input !== null && typeof input === "object") {
    event = input as HttpApiEvent;
  } else {
    throw new GatewayError("INVALID_REQUEST", "Malformed event");
  }

  const method = (event.requestContext?.http?.method ?? event.httpMethod ?? "GET").toUpperCase();
  let path = event.rawPath ?? event.path ?? event.requestContext?.http?.path ?? "/";
  const qIndex = path.indexOf("?");
  if (qIndex >= 0) path = path.slice(0, qIndex);
  if (path.length > 1 && path.endsWith("/")) path = path.replace(/\/+$/, "");

  const headers: Record<string, string | undefined> = {};
  for (const [key, value] of Object.entries(event.headers ?? {})) {
    if (value === undefined) continue;
    headers[key.toLowerCase()] = String(value);
  }
  if (Array.isArray(event.cookies) && event.cookies.length > 0 && headers["cookie"] === undefined) {
    headers["cookie"] = event.cookies.join("; ");
  }

  const body = typeof event.body === "string" ? event.body : null;
  return { method, path, headers, body, isBase64Encoded: event.isBase64Encoded === true };
}

export interface HandlerOverrides {
  config?: GatewayConfig;
  resolver?: DnsResolver;
  transport?: Transport;
  classifier?: (ip: string) => boolean;
  clock?: () => number;
  logger?: Logger;
  keyProvider?: KeyProvider;
}

function jsonResponse(
  payload: unknown,
  statusCode: number,
  requestId: string,
  config: GatewayConfig,
): LambdaProxyResponse {
  return {
    statusCode,
    headers: {
      "Content-Type": "application/json",
      "X-SP-Request-Id": requestId,
      "X-SP-Gateway-Version": config.gatewayVersion,
    },
    body: JSON.stringify(payload),
    isBase64Encoded: false,
  };
}

function decodeRawBody(parsed: ParsedHttpEvent, config: GatewayConfig): Buffer {
  if (parsed.body === null || parsed.body === "") return Buffer.alloc(0);
  if (parsed.isBase64Encoded) {
    const decoded = decodeBase64Strict(parsed.body);
    if (decoded === null) {
      throw new GatewayError("INVALID_REQUEST", "Event body is not valid base64");
    }
    return decoded;
  }
  return Buffer.from(parsed.body, "utf8");
}

export function createHandler(overrides: HandlerOverrides = {}) {
  const config = overrides.config ?? loadConfig();
  const clock = overrides.clock ?? Date.now;
  const logger = overrides.logger ?? (overrides.config ? silentLogger : createLogger(config.logLevel));
  const metrics = new InMemoryMetrics();
  const engine = new ProxyEngine({
    config,
    resolver: overrides.resolver,
    transport: overrides.transport,
    classifier: overrides.classifier,
    clock,
    logger,
  });
  const keyProvider =
    overrides.keyProvider ?? StaticKeyProvider.fromConfig(config.auth);

  return async function handler(event: unknown): Promise<LambdaProxyResponse> {
    const requestId = newRequestId();
    const startedAt = clock();
    let protocol: "v1" | "legacy" | "internal" = "internal";
    try {
      const parsed = parseHttpEvent(event);

      if (parsed.method === "GET" && parsed.path === "/health") {
        return jsonResponse(healthPayload(), 200, requestId, config);
      }
      if (parsed.method === "GET" && parsed.path === "/v1/capabilities") {
        return jsonResponse(capabilitiesPayload(config), 200, requestId, config);
      }
      const legacy = isLegacyRequest(parsed.headers);
      if (legacy) {
        if (parsed.path !== "/v1/proxy" && parsed.path !== "/") {
          throw new GatewayError("INVALID_REQUEST", "Route not found");
        }
      } else if (parsed.path !== "/v1/proxy") {
        throw new GatewayError("INVALID_REQUEST", "Route not found");
      } else if (parsed.method !== "POST") {
        throw new GatewayError("UNSUPPORTED_METHOD", "Only POST is supported for /v1/proxy");
      }

      const rawBody = decodeRawBody(parsed, config);
      if (rawBody.byteLength > config.maxRequestBytes * 2 + 65_536) {
        throw new GatewayError("REQUEST_TOO_LARGE", "Request exceeds maximum allowed size");
      }

      const routed = routeProxyRequest({
        method: parsed.method,
        path: parsed.path,
        headers: parsed.headers,
        rawBody,
        nowSeconds: Math.floor(clock() / 1000),
        config,
        keyProvider,
      });
      protocol = routed.protocol;

      const target = await engine.execute(routed.request);
      const response = normalizeTargetResponse({
        statusCode: target.statusCode,
        headers: target.headers,
        body: target.body,
        requestId,
        gatewayVersion: config.gatewayVersion,
      });

      logger.info("proxy request completed", {
        requestId,
        protocol,
        method: routed.request.method,
        host: safeHost(routed.request.url),
        statusCode: response.statusCode,
        durationMs: clock() - startedAt,
      });
      metrics.record({
        requestId,
        protocol,
        outcome: "success",
        statusCode: response.statusCode,
        durationMs: clock() - startedAt,
      });
      return response;
    } catch (err) {
      const gatewayError =
        err instanceof GatewayError
          ? err
          : new GatewayError("GATEWAY_INTERNAL_ERROR", "Gateway internal error");
      if (!(err instanceof GatewayError)) {
        logger.error("unhandled gateway error", {
          requestId,
          error: err instanceof Error ? err.message : "unknown error",
        });
      } else {
        logger.info("proxy request rejected", {
          requestId,
          protocol,
          errorCode: gatewayError.code,
          durationMs: clock() - startedAt,
        });
      }
      metrics.record({
        requestId,
        protocol,
        outcome: "error",
        statusCode: gatewayError.httpStatus,
        durationMs: clock() - startedAt,
        errorCode: gatewayError.code,
      });
      return errorResponse(gatewayError, requestId, config.gatewayVersion);
    }
  };
}

function safeHost(rawUrl: string): string {
  try {
    return new URL(rawUrl).host;
  } catch {
    return "invalid";
  }
}

export const handler = createHandler();
