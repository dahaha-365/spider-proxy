import { request as undiciRequest } from "undici";
import type { AdapterRequest, AdapterResponse, HttpAdapter } from "../transport.js";

function undiciHeadersToRecord(headers: unknown): Record<string, string[]> {
  const out: Record<string, string[]> = {};
  if (!headers || typeof headers !== "object") return out;
  for (const [key, value] of Object.entries(headers as Record<string, unknown>)) {
    if (value === undefined || value === null) continue;
    const lower = key.toLowerCase();
    if (Array.isArray(value)) {
      out[lower] = value.map((item) => String(item));
    } else {
      out[lower] = [String(value)];
    }
  }
  return out;
}

export function createUndiciAdapter(): HttpAdapter {
  return {
    name: "undici",
    async send(request: AdapterRequest): Promise<AdapterResponse> {
      const options: Record<string, unknown> = {
        method: request.method,
        headers: request.headers,
        body: request.body,
      };
      if (request.signal) options.signal = request.signal;
      if (request.timeoutMs !== undefined && Number.isFinite(request.timeoutMs)) {
        const ms = Math.max(1, Math.ceil(request.timeoutMs));
        options.headersTimeout = ms;
        options.bodyTimeout = ms;
      }
      const response = await undiciRequest(request.url, options as Parameters<typeof undiciRequest>[1]);
      const arrayBuffer = await response.body.arrayBuffer();
      return {
        statusCode: response.statusCode,
        headers: undiciHeadersToRecord(response.headers),
        body: new Uint8Array(arrayBuffer),
      };
    },
  };
}

export const undiciAdapter: HttpAdapter = createUndiciAdapter();
