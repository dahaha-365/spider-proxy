import { readFileSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { dirname, resolve as resolvePath } from "node:path";
import { parse as parseYaml } from "yaml";
import { ConfigError } from "./errors.js";
import {
  DEFAULT_RETRY_CONFIG,
  DEFAULT_SCHEDULER_CONFIG,
  isStrategy,
  type ProxyNode,
  type ProxyNodeInput,
  type RetryConfig,
  type SchedulerConfig,
  type Strategy,
} from "./models.js";

export interface ConcurrencyConfig {
  maxGlobal: number;
  maxPerNode: number;
}

export interface ClientSettings {
  timeoutMs: number;
  maxRetries: number;
  strict: boolean;
  strategy: Strategy;
  concurrency: ConcurrencyConfig;
}

export interface AuthConfig {
  keyId: string;
  secretEnv: string;
  secret: string | null;
}

export interface HealthConfig {
  activeProbe: boolean;
  passiveTracking: boolean;
}

export interface LoggingConfig {
  level: string;
  requestMetrics: boolean;
  sensitiveHeaders: boolean;
}

export interface NormalizedConfig {
  version: 1;
  client: ClientSettings;
  auth: AuthConfig;
  nodesFile: string | null;
  policiesFile: string | null;
  scheduler: SchedulerConfig;
  health: HealthConfig;
  retry: RetryConfig;
  logging: LoggingConfig;
}

export interface PolicyDefaults {
  strategy: Strategy;
  timeoutMs: number;
  maxRetries: number;
  affinity: boolean;
}

export interface PolicyEntryInput {
  domain: string;
  match?: "exact" | "suffix";
  strategy?: Strategy;
  timeoutMs?: number;
  maxRetries?: number;
  affinity?: boolean;
  preferredRegions?: string[];
}

export interface RawPoliciesConfig {
  version?: number;
  defaults?: Partial<PolicyDefaults>;
  policies?: PolicyEntryInput[];
}

export interface NormalizedPolicy extends PolicyDefaults {
  domain: string;
  match: "exact" | "suffix";
  preferredRegions: string[];
}

export type NormalizedNode = ProxyNode;

export interface NormalizedConfigBundle {
  config: NormalizedConfig;
  nodes: NormalizedNode[];
  policyDefaults: PolicyDefaults;
  policies: NormalizedPolicy[];
}

function isObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function expectObject(value: unknown, name: string): Record<string, unknown> {
  if (value === undefined || value === null) return {};
  if (!isObject(value)) throw new ConfigError(name + " must be an object");
  return value;
}

function readNumber(
  value: unknown,
  fallback: number,
  name: string,
  options: { integer?: boolean; min?: number; max?: number; exclusiveMin?: number; exclusiveMax?: number } = {},
): number {
  if (value === undefined || value === null) return fallback;
  if (typeof value !== "number" || !Number.isFinite(value)) {
    throw new ConfigError(name + " must be a finite number");
  }
  if (options.integer && !Number.isInteger(value)) {
    throw new ConfigError(name + " must be an integer");
  }
  if (options.min !== undefined && value < options.min) {
    throw new ConfigError(name + " must be >= " + String(options.min));
  }
  if (options.max !== undefined && value > options.max) {
    throw new ConfigError(name + " must be <= " + String(options.max));
  }
  if (options.exclusiveMin !== undefined && value <= options.exclusiveMin) {
    throw new ConfigError(name + " must be > " + String(options.exclusiveMin));
  }
  if (options.exclusiveMax !== undefined && value >= options.exclusiveMax) {
    throw new ConfigError(name + " must be < " + String(options.exclusiveMax));
  }
  return value;
}

function readBoolean(value: unknown, fallback: boolean, name: string): boolean {
  if (value === undefined || value === null) return fallback;
  if (typeof value !== "boolean") throw new ConfigError(name + " must be a boolean");
  return value;
}

function readString(value: unknown, fallback: string, name: string): string {
  if (value === undefined || value === null) return fallback;
  if (typeof value !== "string") throw new ConfigError(name + " must be a string");
  return value;
}

export function validateStrategy(value: unknown, fallback: Strategy, name: string): Strategy {
  if (value === undefined || value === null) return fallback;
  if (!isStrategy(value)) {
    throw new ConfigError(name + " must be one of: auto, round_robin, random, weighted_random, lowest_latency, highest_success_rate");
  }
  return value;
}

function readStringArray(value: unknown, fallback: string[], name: string): string[] {
  if (value === undefined || value === null) return [...fallback];
  if (!Array.isArray(value)) throw new ConfigError(name + " must be an array");
  const result: string[] = [];
  for (const item of value) {
    if (typeof item !== "string") throw new ConfigError(name + " must contain only strings");
    result.push(item);
  }
  return result;
}

function readNumberArray(value: unknown, fallback: number[], name: string): number[] {
  if (value === undefined || value === null) return [...fallback];
  if (!Array.isArray(value)) throw new ConfigError(name + " must be an array");
  const result: number[] = [];
  for (const item of value) {
    if (typeof item !== "number" || !Number.isInteger(item)) {
      throw new ConfigError(name + " must contain only integers");
    }
    result.push(item);
  }
  return result;
}

export function normalizeNodesConfig(rawNodes: unknown): NormalizedNode[] {
  if (rawNodes === undefined || rawNodes === null) return [];
  if (!isObject(rawNodes)) throw new ConfigError("nodes configuration must be an object");
  if (rawNodes.version !== 1) throw new ConfigError("nodes configuration version must be 1");
  if (!Array.isArray(rawNodes.nodes)) throw new ConfigError("nodes configuration must contain a nodes array");
  const seen = new Set<string>();
  const nodes: NormalizedNode[] = [];
  for (let index = 0; index < rawNodes.nodes.length; index += 1) {
    const entry = rawNodes.nodes[index];
    const name = "nodes[" + String(index) + "]";
    if (!isObject(entry)) throw new ConfigError(name + " must be an object");
    if (typeof entry.id !== "string" || entry.id.length === 0) {
      throw new ConfigError(name + ".id must be a non-empty string");
    }
    if (seen.has(entry.id)) throw new ConfigError("Duplicate node id: " + entry.id);
    seen.add(entry.id);
    if (typeof entry.endpoint !== "string" || !/^https?:\/\//i.test(entry.endpoint)) {
      throw new ConfigError(name + ".endpoint must be an http(s) URL");
    }
    let region: string | null = null;
    if (entry.region !== undefined && entry.region !== null) {
      if (typeof entry.region !== "string") throw new ConfigError(name + ".region must be a string");
      region = entry.region;
    }
    nodes.push({
      id: entry.id,
      region,
      endpoint: entry.endpoint,
      enabled: readBoolean(entry.enabled, true, name + ".enabled"),
      weight: readNumber(entry.weight, 100, name + ".weight", { min: 0, max: 1000 }),
    });
  }
  return nodes;
}

export function normalizePoliciesConfig(
  rawPolicies: unknown,
  client: Pick<ClientSettings, "strategy" | "timeoutMs" | "maxRetries">,
): { policyDefaults: PolicyDefaults; policies: NormalizedPolicy[] } {
  if (rawPolicies === undefined || rawPolicies === null) {
    return {
      policyDefaults: {
        strategy: client.strategy,
        timeoutMs: client.timeoutMs,
        maxRetries: client.maxRetries,
        affinity: false,
      },
      policies: [],
    };
  }
  if (!isObject(rawPolicies)) throw new ConfigError("policies configuration must be an object");
  if (rawPolicies.version !== 1) throw new ConfigError("policies configuration version must be 1");
  const defaultsRaw = expectObject(rawPolicies.defaults, "policies.defaults");
  const policyDefaults: PolicyDefaults = {
    strategy: validateStrategy(defaultsRaw.strategy, client.strategy, "policies.defaults.strategy"),
    timeoutMs: readNumber(defaultsRaw.timeoutMs, client.timeoutMs, "policies.defaults.timeoutMs", {
      integer: true,
      min: 1000,
      max: 24000,
    }),
    maxRetries: readNumber(defaultsRaw.maxRetries, client.maxRetries, "policies.defaults.maxRetries", {
      integer: true,
      min: 0,
      max: 10,
    }),
    affinity: readBoolean(defaultsRaw.affinity, false, "policies.defaults.affinity"),
  };

  let rawList: unknown[] = [];
  if (rawPolicies.policies !== undefined && rawPolicies.policies !== null) {
    if (!Array.isArray(rawPolicies.policies)) throw new ConfigError("policies.policies must be an array");
    rawList = rawPolicies.policies;
  }

  const policies: NormalizedPolicy[] = [];
  for (let index = 0; index < rawList.length; index += 1) {
    const entry = rawList[index];
    const name = "policies[" + String(index) + "]";
    if (!isObject(entry)) throw new ConfigError(name + " must be an object");
    if (typeof entry.domain !== "string" || entry.domain.length === 0) {
      throw new ConfigError(name + ".domain must be a non-empty string");
    }
    let match: "exact" | "suffix" = "suffix";
    if (entry.match !== undefined && entry.match !== null) {
      if (entry.match !== "exact" && entry.match !== "suffix") {
        throw new ConfigError(name + ".match must be 'exact' or 'suffix'");
      }
      match = entry.match;
    }
    let preferredRegions: string[] = [];
    if (entry.preferredRegions !== undefined && entry.preferredRegions !== null) {
      if (!Array.isArray(entry.preferredRegions)) {
        throw new ConfigError(name + ".preferredRegions must be an array");
      }
      for (const region of entry.preferredRegions) {
        if (typeof region !== "string") {
          throw new ConfigError(name + ".preferredRegions must contain only strings");
        }
      }
      preferredRegions = [...(entry.preferredRegions as string[])];
    }
    policies.push({
      domain: entry.domain,
      match,
      strategy: validateStrategy(entry.strategy, policyDefaults.strategy, name + ".strategy"),
      timeoutMs: readNumber(entry.timeoutMs, policyDefaults.timeoutMs, name + ".timeoutMs", {
        integer: true,
        min: 1000,
        max: 24000,
      }),
      maxRetries: readNumber(entry.maxRetries, policyDefaults.maxRetries, name + ".maxRetries", {
        integer: true,
        min: 0,
        max: 10,
      }),
      affinity: readBoolean(entry.affinity, policyDefaults.affinity, name + ".affinity"),
      preferredRegions,
    });
  }

  return { policyDefaults, policies };
}

export function normalizeConfig(
  rawConfig: unknown,
  rawNodes?: unknown,
  rawPolicies?: unknown,
): NormalizedConfigBundle {
  if (!isObject(rawConfig)) throw new ConfigError("Configuration must be an object");
  if (rawConfig.version !== 1) throw new ConfigError("Configuration version must be 1");

  const clientRaw = expectObject(rawConfig.client, "client");
  const concurrencyRaw = expectObject(clientRaw.concurrency, "client.concurrency");
  const client: ClientSettings = {
    timeoutMs: readNumber(clientRaw.timeoutMs, 25000, "client.timeoutMs", { integer: true, min: 100 }),
    maxRetries: readNumber(clientRaw.maxRetries, 2, "client.maxRetries", { integer: true, min: 0 }),
    strict: readBoolean(clientRaw.strict, true, "client.strict"),
    strategy: validateStrategy(clientRaw.strategy, "auto", "client.strategy"),
    concurrency: {
      maxGlobal: readNumber(concurrencyRaw.maxGlobal, 20, "client.concurrency.maxGlobal", {
        integer: true,
        min: 1,
      }),
      maxPerNode: readNumber(concurrencyRaw.maxPerNode, 5, "client.concurrency.maxPerNode", {
        integer: true,
        min: 1,
      }),
    },
  };

  if (!isObject(rawConfig.auth)) throw new ConfigError("auth configuration is required");
  const authRaw = rawConfig.auth;
  if (typeof authRaw.keyId !== "string" || authRaw.keyId.length === 0) {
    throw new ConfigError("auth.keyId must be a non-empty string");
  }
  const secretEnv = readString(authRaw.secretEnv, "SPIDER_PROXY_SECRET", "auth.secretEnv");
  let secret: string | null = null;
  if (authRaw.secret !== undefined && authRaw.secret !== null) {
    if (typeof authRaw.secret !== "string") throw new ConfigError("auth.secret must be a string");
    secret = authRaw.secret;
  }

  let nodesFile: string | null = null;
  if (rawConfig.nodesFile !== undefined && rawConfig.nodesFile !== null) {
    if (typeof rawConfig.nodesFile !== "string") throw new ConfigError("nodesFile must be a string");
    nodesFile = rawConfig.nodesFile;
  }
  let policiesFile: string | null = null;
  if (rawConfig.policiesFile !== undefined && rawConfig.policiesFile !== null) {
    if (typeof rawConfig.policiesFile !== "string") throw new ConfigError("policiesFile must be a string");
    policiesFile = rawConfig.policiesFile;
  }

  const schedulerRaw = expectObject(rawConfig.scheduler, "scheduler");
  const d = DEFAULT_SCHEDULER_CONFIG;
  const scheduler: SchedulerConfig = {
    minSamples: readNumber(schedulerRaw.minSamples, d.minSamples, "scheduler.minSamples", {
      integer: true,
      min: 1,
    }),
    sampleWindow: readNumber(schedulerRaw.sampleWindow, d.sampleWindow, "scheduler.sampleWindow", {
      integer: true,
      min: 1,
    }),
    failureThreshold: readNumber(schedulerRaw.failureThreshold, d.failureThreshold, "scheduler.failureThreshold", {
      min: 0,
      max: 1,
    }),
    cooldownMs: readNumber(schedulerRaw.cooldownMs, d.cooldownMs, "scheduler.cooldownMs", {
      integer: true,
      min: 0,
    }),
    recoverySuccesses: readNumber(schedulerRaw.recoverySuccesses, d.recoverySuccesses, "scheduler.recoverySuccesses", {
      integer: true,
      min: 1,
    }),
    targetLatencyMs: readNumber(schedulerRaw.targetLatencyMs, d.targetLatencyMs, "scheduler.targetLatencyMs", {
      exclusiveMin: 0,
    }),
    latencyAlpha: readNumber(schedulerRaw.latencyAlpha, d.latencyAlpha, "scheduler.latencyAlpha", {
      exclusiveMin: 0,
      max: 1,
    }),
    betaAlpha: readNumber(schedulerRaw.betaAlpha, d.betaAlpha, "scheduler.betaAlpha", { min: 0 }),
    betaBeta: readNumber(schedulerRaw.betaBeta, d.betaBeta, "scheduler.betaBeta", { min: 0 }),
    openAfterConsecutiveFailures: readNumber(
      schedulerRaw.openAfterConsecutiveFailures,
      d.openAfterConsecutiveFailures,
      "scheduler.openAfterConsecutiveFailures",
      { integer: true, min: 1 },
    ),
  };

  const healthRaw = expectObject(rawConfig.health, "health");
  const health: HealthConfig = {
    activeProbe: readBoolean(healthRaw.activeProbe, false, "health.activeProbe"),
    passiveTracking: readBoolean(healthRaw.passiveTracking, true, "health.passiveTracking"),
  };

  const retryRaw = expectObject(rawConfig.retry, "retry");
  const rd = DEFAULT_RETRY_CONFIG;
  const retry: RetryConfig = {
    retryableMethods: readStringArray(retryRaw.retryableMethods, rd.retryableMethods, "retry.retryableMethods"),
    retryableStatuses: readNumberArray(retryRaw.retryableStatuses, rd.retryableStatuses, "retry.retryableStatuses"),
    maxAttempts: readNumber(retryRaw.maxAttempts, rd.maxAttempts, "retry.maxAttempts", { integer: true, min: 1 }),
    backoffBaseMs: readNumber(retryRaw.backoffBaseMs, rd.backoffBaseMs, "retry.backoffBaseMs", {
      integer: true,
      min: 0,
    }),
    backoffMaxMs: readNumber(retryRaw.backoffMaxMs, rd.backoffMaxMs, "retry.backoffMaxMs", {
      integer: true,
      min: 0,
    }),
    jitter: readBoolean(retryRaw.jitter, rd.jitter, "retry.jitter"),
  };

  const loggingRaw = expectObject(rawConfig.logging, "logging");
  const logging: LoggingConfig = {
    level: readString(loggingRaw.level, "INFO", "logging.level"),
    requestMetrics: readBoolean(loggingRaw.requestMetrics, true, "logging.requestMetrics"),
    sensitiveHeaders: readBoolean(loggingRaw.sensitiveHeaders, false, "logging.sensitiveHeaders"),
  };

  const config: NormalizedConfig = {
    version: 1,
    client,
    auth: { keyId: authRaw.keyId, secretEnv, secret },
    nodesFile,
    policiesFile,
    scheduler,
    health,
    retry,
    logging,
  };

  const nodes = normalizeNodesConfig(rawNodes);
  const { policyDefaults, policies } = normalizePoliciesConfig(rawPolicies, client);

  return { config, nodes, policyDefaults, policies };
}

export function resolveConfig(
  rawConfig: unknown,
  rawNodes?: unknown,
  rawPolicies?: unknown,
): NormalizedConfigBundle {
  return normalizeConfig(rawConfig, rawNodes, rawPolicies);
}

function parseYamlText(text: string, label: string): unknown {
  try {
    const parsed: unknown = parseYaml(text);
    if (parsed === null || parsed === undefined) {
      throw new ConfigError(label + " is empty");
    }
    return parsed;
  } catch (err) {
    if (err instanceof ConfigError) throw err;
    const message = err instanceof Error ? err.message : String(err);
    throw new ConfigError("Failed to parse " + label + ": " + message);
  }
}

function yamlTextSync(filePath: string, label: string): string {
  try {
    return readFileSync(filePath, "utf8");
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    throw new ConfigError("Failed to read " + label + " " + filePath + ": " + message);
  }
}

async function yamlText(filePath: string, label: string): Promise<string> {
  try {
    return await readFile(filePath, "utf8");
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    throw new ConfigError("Failed to read " + label + " " + filePath + ": " + message);
  }
}

function loadedPaths(rawMain: unknown, configPath: string): { nodesPath: string | null; policiesPath: string | null } {
  const preliminary = normalizeConfig(rawMain, undefined, undefined);
  const baseDir = dirname(resolvePath(configPath));
  return {
    nodesPath: preliminary.config.nodesFile ? resolvePath(baseDir, preliminary.config.nodesFile) : null,
    policiesPath: preliminary.config.policiesFile ? resolvePath(baseDir, preliminary.config.policiesFile) : null,
  };
}

export function loadConfigFileSync(configPath: string): NormalizedConfigBundle {
  const rawMain = parseYamlText(yamlTextSync(configPath, "config file"), "config file " + configPath);
  const { nodesPath, policiesPath } = loadedPaths(rawMain, configPath);
  const rawNodes =
    nodesPath !== null ? parseYamlText(yamlTextSync(nodesPath, "nodes file"), "nodes file " + nodesPath) : undefined;
  const rawPolicies =
    policiesPath !== null
      ? parseYamlText(yamlTextSync(policiesPath, "policies file"), "policies file " + policiesPath)
      : undefined;
  return normalizeConfig(rawMain, rawNodes, rawPolicies);
}

export async function loadConfigFile(configPath: string): Promise<NormalizedConfigBundle> {
  const rawMain = parseYamlText(await yamlText(configPath, "config file"), "config file " + configPath);
  const { nodesPath, policiesPath } = loadedPaths(rawMain, configPath);
  const rawNodes =
    nodesPath !== null
      ? parseYamlText(await yamlText(nodesPath, "nodes file"), "nodes file " + nodesPath)
      : undefined;
  const rawPolicies =
    policiesPath !== null
      ? parseYamlText(await yamlText(policiesPath, "policies file"), "policies file " + policiesPath)
      : undefined;
  return normalizeConfig(rawMain, rawNodes, rawPolicies);
}

export function resolveSecret(
  config: NormalizedConfig,
  overrides: { secret?: string; env?: Record<string, string | undefined> } = {},
): string | null {
  if (typeof overrides.secret === "string" && overrides.secret.length > 0) return overrides.secret;
  if (typeof config.auth.secret === "string" && config.auth.secret.length > 0) return config.auth.secret;
  const env = overrides.env ?? process.env;
  const value = env[config.auth.secretEnv];
  if (typeof value === "string" && value.length > 0) return value;
  return null;
}

export type { ProxyNodeInput };
