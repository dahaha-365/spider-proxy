import { access, readFile } from "node:fs/promises";
import { resolve } from "node:path";
import YAML from "yaml";
import {
  DEPLOYMENT_DIR,
  SERVICE_NAME,
  isMain,
  loadEnvironments,
  loadRegions,
  type EnvironmentsFile,
  type RegionsFile,
} from "./lib";

const AWS_REGION_RE = /^[a-z]{2}(-gov)?-[a-z]+-\d$/;
const KNOWN_REGIONS = new Set([
  "us-east-1", "us-east-2", "us-west-1", "us-west-2",
  "eu-central-1", "eu-west-1", "eu-west-2", "eu-west-3", "eu-north-1", "eu-south-1",
  "ap-northeast-1", "ap-northeast-2", "ap-northeast-3", "ap-southeast-1", "ap-southeast-2",
  "ap-south-1", "sa-east-1", "ca-central-1", "me-central-1", "af-south-1", "il-central-1",
]);
const LOG_LEVELS = new Set(["debug", "info", "warn", "error"]);

export interface ValidationResult {
  errors: string[];
  warnings: string[];
}

function validateRegions(regions: RegionsFile, result: ValidationResult): void {
  if (!regions || typeof regions !== "object") {
    result.errors.push("regions.yaml: must be an object");
    return;
  }
  if (regions.version !== 1) result.errors.push("regions.yaml: version must be 1");
  if (!Array.isArray(regions.regions) || regions.regions.length === 0) {
    result.errors.push("regions.yaml: regions must be a non-empty array");
    return;
  }
  const seen = new Set<string>();
  let enabledCount = 0;
  regions.regions.forEach((region, index) => {
    const label = `regions.yaml: regions[${index}]`;
    if (!region || typeof region !== "object") {
      result.errors.push(`${label}: must be an object`);
      return;
    }
    if (typeof region.id !== "string" || !AWS_REGION_RE.test(region.id)) {
      result.errors.push(`${label}: invalid AWS region id "${String(region.id)}"`);
    } else {
      if (!KNOWN_REGIONS.has(region.id)) result.warnings.push(`${label}: "${region.id}" is not in the known region list`);
      if (seen.has(region.id)) result.errors.push(`${label}: duplicate region id "${region.id}"`);
      seen.add(region.id);
    }
    if (typeof region.enabled !== "boolean") result.errors.push(`${label}: enabled must be boolean`);
    if (region.enabled === true) enabledCount++;
    if (typeof region.priority !== "number" || !Number.isFinite(region.priority)) {
      result.errors.push(`${label}: priority must be a number`);
    }
    if (!Array.isArray(region.tags) || region.tags.some((t) => typeof t !== "string")) {
      result.errors.push(`${label}: tags must be an array of strings`);
    }
  });
  if (enabledCount === 0) result.errors.push("regions.yaml: at least one region must be enabled");
}

function validateEnvironments(environments: EnvironmentsFile, result: ValidationResult): void {
  if (!environments || typeof environments !== "object") {
    result.errors.push("environments.yaml: must be an object");
    return;
  }
  if (environments.version !== 1) result.errors.push("environments.yaml: version must be 1");
  const envs = environments.environments;
  if (!envs || typeof envs !== "object" || Object.keys(envs).length === 0) {
    result.errors.push("environments.yaml: environments must be a non-empty map");
    return;
  }
  for (const required of ["dev", "staging", "prod"]) {
    if (!envs[required]) result.errors.push(`environments.yaml: missing environment "${required}"`);
  }
  for (const [name, env] of Object.entries(envs)) {
    const label = `environments.yaml: environments.${name}`;
    if (!env || typeof env !== "object") {
      result.errors.push(`${label}: must be an object`);
      continue;
    }
    if (typeof env.name !== "string" || env.name.length === 0) result.errors.push(`${label}.name must be a non-empty string`);
    if (typeof env.legacyEnabled !== "boolean") result.errors.push(`${label}.legacyEnabled must be boolean`);
    if (!LOG_LEVELS.has(env.logLevel)) result.errors.push(`${label}.logLevel must be one of debug|info|warn|error`);
    if (!Array.isArray(env.corsOrigins) || env.corsOrigins.some((o) => typeof o !== "string")) {
      result.errors.push(`${label}.corsOrigins must be an array of strings`);
    }
    if (!Number.isInteger(env.logRetentionDays) || env.logRetentionDays < 1) {
      result.errors.push(`${label}.logRetentionDays must be a positive integer`);
    }
  }
}

async function exists(path: string): Promise<boolean> {
  try {
    await access(path);
    return true;
  } catch {
    return false;
  }
}

export async function validateConfig(baseDir: string = DEPLOYMENT_DIR): Promise<ValidationResult> {
  const result: ValidationResult = { errors: [], warnings: [] };

  try {
    const regions = await loadRegions(baseDir);
    validateRegions(regions, result);
  } catch (err) {
    result.errors.push(`regions.yaml: ${err instanceof Error ? err.message : String(err)}`);
  }

  let environments: EnvironmentsFile | null = null;
  try {
    environments = await loadEnvironments(baseDir);
    validateEnvironments(environments, result);
  } catch (err) {
    result.errors.push(`environments.yaml: ${err instanceof Error ? err.message : String(err)}`);
  }

  if (environments && environments.environments) {
    for (const [stage, env] of Object.entries(environments.environments)) {
      const stageFile = resolve(baseDir, `serverless.${stage}.yml`);
      if (!(await exists(stageFile))) {
        result.errors.push(`serverless.${stage}.yml: file is missing`);
        continue;
      }
      try {
        const parsed = YAML.parse(await readFile(stageFile, "utf8")) as {
          custom?: { environmentConfig?: Record<string, unknown> };
        };
        const cfg = parsed.custom?.environmentConfig;
        if (!cfg || typeof cfg !== "object") {
          result.errors.push(`serverless.${stage}.yml: custom.environmentConfig is missing`);
          continue;
        }
        for (const key of ["environmentName", "legacyEnabled", "logLevel", "logRetentionDays"] as const) {
          const expected = key === "environmentName" ? env.name : env[key];
          if (cfg[key] !== expected) {
            result.errors.push(`serverless.${stage}.yml: custom.environmentConfig.${key} does not match environments.yaml`);
          }
        }
        if (JSON.stringify(cfg.corsOrigins ?? null) !== JSON.stringify(env.corsOrigins)) {
          result.errors.push(`serverless.${stage}.yml: custom.environmentConfig.corsOrigins does not match environments.yaml`);
        }
      } catch (err) {
        result.errors.push(`serverless.${stage}.yml: ${err instanceof Error ? err.message : String(err)}`);
      }
    }
  }

  try {
    const raw = await readFile(resolve(baseDir, "serverless.yml"), "utf8");
    const parsed = YAML.parse(raw) as {
      service?: unknown;
      frameworkVersion?: unknown;
      plugins?: unknown;
      provider?: {
        name?: string;
        runtime?: string;
        architecture?: string;
        memorySize?: number;
        timeout?: number;
        environment?: Record<string, unknown>;
      };
      functions?: Record<string, { handler?: string; events?: unknown[] }>;
    };
    if (parsed.service !== SERVICE_NAME) result.errors.push(`serverless.yml: service must be "${SERVICE_NAME}"`);
    if (String(parsed.frameworkVersion) !== "4") result.errors.push("serverless.yml: frameworkVersion must be '4'");
    if (!Array.isArray(parsed.plugins) || !parsed.plugins.includes("serverless-esbuild")) {
      result.errors.push("serverless.yml: serverless-esbuild plugin must be configured");
    }
    const provider = parsed.provider;
    if (!provider) {
      result.errors.push("serverless.yml: provider is missing");
    } else {
      if (provider.name !== "aws") result.errors.push("serverless.yml: provider.name must be aws");
      if (provider.runtime !== "nodejs24.x") result.errors.push("serverless.yml: provider.runtime must be nodejs24.x");
      if (provider.architecture !== "arm64") result.errors.push("serverless.yml: provider.architecture must be arm64");
      if (provider.memorySize !== 1024) result.errors.push("serverless.yml: provider.memorySize must be 1024");
      if (provider.timeout !== 28) result.errors.push("serverless.yml: provider.timeout must be 28");
      const env = provider.environment ?? {};
      for (const key of [
        "SP_PROTOCOL_VERSION", "SP_LEGACY_ENABLED", "SP_AUTH_KEY_ID", "SP_AUTH_SECRET",
        "SP_MAX_REQUEST_BYTES", "SP_MAX_RESPONSE_BYTES", "SP_MAX_REDIRECTS",
        "SP_TARGET_TIMEOUT_MS", "SP_LOG_LEVEL",
      ]) {
        if (!(key in env)) result.errors.push(`serverless.yml: provider.environment is missing ${key}`);
      }
      const secretValue = String(env.SP_AUTH_SECRET ?? "");
      if (secretValue !== "" && !secretValue.includes("${")) {
        result.errors.push("serverless.yml: SP_AUTH_SECRET must not be hardcoded; inject via environment or SSM/Secrets Manager");
      }
    }
    const functions = parsed.functions ?? {};
    for (const [fnName, expectedPath] of [["proxy", "/v1/proxy"], ["health", "/health"], ["capabilities", "/v1/capabilities"]] as const) {
      const fn = functions[fnName];
      if (!fn) {
        result.errors.push(`serverless.yml: function "${fnName}" is missing`);
        continue;
      }
      if (typeof fn.handler !== "string" || !fn.handler.endsWith(".handler")) {
        result.errors.push(`serverless.yml: function "${fnName}" handler is invalid`);
      }
      const text = JSON.stringify(fn.events ?? []);
      if (!text.includes(expectedPath)) {
        result.errors.push(`serverless.yml: function "${fnName}" must expose ${expectedPath}`);
      }
    }
  } catch (err) {
    result.errors.push(`serverless.yml: ${err instanceof Error ? err.message : String(err)}`);
  }

  return result;
}

if (isMain(import.meta.url)) {
  const result = await validateConfig();
  for (const warning of result.warnings) console.warn(`WARN  ${warning}`);
  for (const error of result.errors) console.error(`ERROR ${error}`);
  if (result.errors.length > 0) {
    console.error(`Configuration validation failed with ${result.errors.length} error(s).`);
    process.exitCode = 1;
  } else {
    console.log("Deployment configuration is valid.");
  }
}
