import type { SchedulerConfig, RetryConfig, ProxyNodeInput, Strategy } from "./models.js";
import type { GatewayTransportOptions, HttpAdapter, Transport } from "./transport.js";
import type { RawPoliciesConfig } from "./config.js";

export interface Logger {
  debug(message: string, meta?: Record<string, unknown>): void;
  info(message: string, meta?: Record<string, unknown>): void;
  warn(message: string, meta?: Record<string, unknown>): void;
  error(message: string, meta?: Record<string, unknown>): void;
}

export interface ProxyMetricEvent {
  type: string;
  [key: string]: unknown;
}

export interface MetricsCollector {
  record(event: ProxyMetricEvent): void;
}

export interface SpiderProxyOptions {
  configFile?: string;
  nodes?: ProxyNodeInput[];
  policies?: RawPoliciesConfig;
  strategy?: Strategy;
  timeoutMs?: number;
  maxRetries?: number;
  strict?: boolean;
  secret?: string;
  keyId?: string;
  logger?: Logger;
  transport?: Transport;
  adapter?: HttpAdapter;
  metrics?: MetricsCollector;
  clock?: () => number;
  rng?: () => number;
  fetch?: GatewayTransportOptions["fetch"];
  retry?: Partial<RetryConfig>;
  scheduler?: Partial<SchedulerConfig>;
  env?: Record<string, string | undefined>;
}

export interface RequestOptions {
  region?: string;
  strategy?: Strategy;
  sessionKey?: string;
  timeoutMs?: number;
  maxRetries?: number;
  idempotent?: boolean;
  signal?: AbortSignal;
  headers?: Record<string, string>;
  body?: Uint8Array | ArrayBuffer | string | null;
  json?: unknown;
  followRedirects?: boolean;
  maxRedirects?: number;
  maxResponseBytes?: number;
  query?: Record<string, string | number | boolean>;
}
