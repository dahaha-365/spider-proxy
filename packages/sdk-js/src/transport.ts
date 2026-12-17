import { createBunAdapter } from "./adapters/bun.js";
import { createFetchAdapter } from "./adapters/fetch.js";

export interface AdapterRequest {
  url: string;
  method: string;
  headers: Record<string, string>;
  body: Uint8Array;
  signal?: AbortSignal;
  timeoutMs?: number;
}

export interface AdapterResponse {
  statusCode: number;
  headers: Record<string, string[]>;
  body: Uint8Array;
  isBase64Encoded?: boolean;
  decoded?: boolean;
}

export interface HttpAdapter {
  readonly name: string;
  send(request: AdapterRequest): Promise<AdapterResponse>;
  close?(): Promise<void> | void;
}

export interface TransportRequest {
  nodeId: string;
  endpoint: string;
  url: string;
  method: string;
  headers: Record<string, string>;
  body: Uint8Array;
  timeoutMs: number;
  signal?: AbortSignal;
}

export interface TransportResponse {
  statusCode: number;
  headers: Record<string, string | string[] | undefined>;
  body: Uint8Array | string;
  isBase64Encoded?: boolean;
  /** When false, the body is base64 text that the client must decode. */
  decoded?: boolean;
}

export interface Transport {
  send(request: TransportRequest): Promise<TransportResponse>;
  close?(): Promise<void> | void;
}

export type FetchLike = (input: any, init?: any) => Promise<any>;

export function selectDefaultAdapter(fetchImpl?: FetchLike): HttpAdapter {
  if (fetchImpl) return createFetchAdapter(fetchImpl);
  const globalFetch = (globalThis as { fetch?: FetchLike }).fetch;
  const bun = (globalThis as { Bun?: unknown }).Bun;
  if (bun !== undefined) return createBunAdapter(globalFetch);
  if (typeof globalFetch === "function") return createFetchAdapter(globalFetch);
  throw new Error("No fetch implementation available; pass options.fetch or a custom transport");
}

export interface GatewayTransportOptions {
  adapter?: HttpAdapter;
  fetch?: FetchLike;
}

/** Default Transport: sends the already-signed Protocol V1 request through an HTTP adapter. */
export class GatewayTransport implements Transport {
  private readonly adapter: HttpAdapter;

  constructor(options: GatewayTransportOptions = {}) {
    this.adapter = options.adapter ?? selectDefaultAdapter(options.fetch);
  }

  async send(request: TransportRequest): Promise<TransportResponse> {
    const response = await this.adapter.send({
      url: request.url,
      method: request.method,
      headers: request.headers,
      body: request.body,
      signal: request.signal,
      timeoutMs: request.timeoutMs,
    });
    return {
      statusCode: response.statusCode,
      headers: response.headers,
      body: response.body,
      isBase64Encoded: response.isBase64Encoded,
      decoded: response.decoded,
    };
  }

  async close(): Promise<void> {
    await this.adapter.close?.();
  }
}

export function createGatewayTransport(options: GatewayTransportOptions = {}): GatewayTransport {
  return new GatewayTransport(options);
}
