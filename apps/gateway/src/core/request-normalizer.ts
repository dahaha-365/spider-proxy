import { z } from "zod";
import { SUPPORTED_METHODS, type GatewayLimits } from "../config/limits";
import { decodeBase64Strict } from "../utils/base64";
import { GatewayError } from "./error-mapper";

export interface NormalizedOptions {
  timeoutMs: number;
  followRedirects: boolean;
  maxRedirects: number;
  maxResponseBytes: number;
}

export interface NormalizedProxyRequest {
  url: string;
  method: string;
  headers: Record<string, string>;
  body: Buffer | null;
  options: NormalizedOptions;
}

const headersSchema = z.record(z.string().max(16_384)).refine((h) => Object.keys(h).length <= 256, {
  message: "Too many headers",
});

const proxyRequestSchema = z
  .object({
    url: z.string().min(1).max(8192),
    method: z.enum(SUPPORTED_METHODS),
    headers: headersSchema,
    body: z.union([
      z.null(),
      z
        .object({
          encoding: z.literal("base64"),
          data: z.string(),
        })
        .strict(),
    ]),
    options: z
      .object({
        timeoutMs: z.number().int().min(1000).max(24000),
        followRedirects: z.boolean(),
        maxRedirects: z.number().int().min(0).max(5),
        maxResponseBytes: z.number().int().min(1).max(4_194_304),
      })
      .strict(),
  })
  .strict();

function invalid(message: string): GatewayError {
  return new GatewayError("INVALID_REQUEST", message);
}

export function normalizeProxyRequest(raw: unknown, limits: GatewayLimits): NormalizedProxyRequest {
  if (raw === null || typeof raw !== "object" || Array.isArray(raw)) {
    throw invalid("Request body must be a JSON object");
  }

  const copy: Record<string, unknown> = { ...(raw as Record<string, unknown>) };
  if (typeof copy.method === "string") {
    const upper = copy.method.trim().toUpperCase();
    if (!(SUPPORTED_METHODS as readonly string[]).includes(upper)) {
      throw new GatewayError("UNSUPPORTED_METHOD", "HTTP method is not supported");
    }
    copy.method = upper;
  }

  const parsed = proxyRequestSchema.safeParse(copy);
  if (!parsed.success) {
    const issue = parsed.error.issues[0];
    const path = issue && issue.path.length > 0 ? issue.path.join(".") : "request";
    const msg = issue ? issue.message : "Request validation failed";
    throw invalid(`Invalid request (${path}): ${msg}`);
  }
  const request = parsed.data;

  let body: Buffer | null = null;
  if (request.body !== null) {
    const decoded = decodeBase64Strict(request.body.data);
    if (decoded === null) {
      throw invalid("Request body data is not valid base64");
    }
    if (decoded.length > limits.maxRequestBytes) {
      throw new GatewayError("REQUEST_TOO_LARGE", "Request body exceeds maximum allowed size");
    }
    if (decoded.length > 0) {
      if (request.method === "GET" || request.method === "HEAD") {
        throw invalid(`${request.method} requests must not include a body`);
      }
      body = decoded;
    }
  }

  return {
    url: request.url,
    method: request.method,
    headers: { ...request.headers },
    body,
    options: {
      timeoutMs: Math.min(request.options.timeoutMs, limits.targetTimeoutMs),
      followRedirects: request.options.followRedirects,
      maxRedirects: Math.min(request.options.maxRedirects, limits.maxRedirects),
      maxResponseBytes: Math.min(request.options.maxResponseBytes, limits.maxResponseBytes),
    },
  };
}
