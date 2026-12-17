import { mkdir, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import {
  DEPLOYMENT_DIR,
  SERVICE_NAME,
  boolFlag,
  defaultRunner,
  enabledRegions,
  formatCommand,
  isMain,
  loadRegions,
  parseCliArgs,
  stringFlag,
  type CommandRunner,
  type RegionConfig,
} from "./lib";

export interface EndpointNode {
  id: string;
  region: string;
  endpoint: string;
  enabled: true;
  weight: 100;
}

export interface EndpointsFile {
  version: 1;
  stage: string;
  generatedAt: string;
  nodes: EndpointNode[];
}

export interface CollectFailure {
  region: string;
  reason: string;
}

export interface CollectResult {
  file: EndpointsFile;
  failures: CollectFailure[];
}

const ENDPOINT_OUTPUT_KEYS = ["HttpApiUrl", "ServiceEndpoint", "ApiUrl", "ProxyEndpoint", "Endpoint"];

export function parseStackOutputs(outputs: unknown): string | null {
  if (!Array.isArray(outputs)) return null;
  const entries = outputs.filter(
    (o): o is { OutputKey?: unknown; OutputValue?: unknown } => o !== null && typeof o === "object",
  );
  for (const key of ENDPOINT_OUTPUT_KEYS) {
    const found = entries.find((o) => typeof o.OutputKey === "string" && o.OutputKey.toLowerCase() === key.toLowerCase());
    if (found && typeof found.OutputValue === "string" && /^https?:\/\//.test(found.OutputValue)) {
      return found.OutputValue.replace(/\/+$/, "");
    }
  }
  const anyUrl = entries.find((o) => typeof o.OutputValue === "string" && /^https?:\/\//.test(o.OutputValue));
  return anyUrl && typeof anyUrl.OutputValue === "string" ? anyUrl.OutputValue.replace(/\/+$/, "") : null;
}

export async function collectEndpoints(options: {
  stage: string;
  regions: RegionConfig[];
  runner?: CommandRunner;
  dryRun?: boolean;
  env?: Record<string, string | undefined>;
  awsBin?: string;
  now?: () => Date;
  log?: (line: string) => void;
}): Promise<CollectResult> {
  const runner = options.runner ?? defaultRunner;
  const awsBin = options.awsBin ?? process.env.AWS_BIN ?? "aws";
  const log = options.log ?? ((line: string) => console.log(line));
  const nodes: EndpointNode[] = [];
  const failures: CollectFailure[] = [];

  for (const region of options.regions) {
    const stackName = `${SERVICE_NAME}-${options.stage}`;
    const args = [
      "cloudformation",
      "describe-stacks",
      "--stack-name",
      stackName,
      "--region",
      region.id,
      "--query",
      "Stacks[0].Outputs",
      "--output",
      "json",
    ];
    log(`[collect] ${region.id}: ${formatCommand(awsBin, args)}`);
    if (options.dryRun) continue;

    const result = await runner(awsBin, args, { env: options.env });
    if (result.exitCode !== 0) {
      const reason = (result.stderr || result.stdout || `exit ${result.exitCode}`).trim();
      failures.push({ region: region.id, reason });
      log(`[collect] ${region.id}: FAILED: ${reason}`);
      continue;
    }
    let outputs: unknown;
    try {
      outputs = JSON.parse(result.stdout);
    } catch {
      failures.push({ region: region.id, reason: "invalid JSON from aws cli" });
      log(`[collect] ${region.id}: FAILED: invalid JSON from aws cli`);
      continue;
    }
    const endpoint = parseStackOutputs(outputs);
    if (!endpoint) {
      failures.push({ region: region.id, reason: "no HTTP API endpoint output found" });
      log(`[collect] ${region.id}: FAILED: no endpoint output found`);
      continue;
    }
    nodes.push({ id: `aws-${region.id}`, region: region.id, endpoint, enabled: true, weight: 100 });
    log(`[collect] ${region.id}: ${endpoint}`);
  }

  const file: EndpointsFile = {
    version: 1,
    stage: options.stage,
    generatedAt: (options.now ?? (() => new Date()))().toISOString(),
    nodes,
  };
  return { file, failures };
}

async function main(): Promise<void> {
  const { flags } = parseCliArgs(process.argv.slice(2));
  const stage = stringFlag(flags, "stage") ?? process.env.STAGE ?? "dev";
  const dryRun = boolFlag(flags, "dry-run");
  const outPath = resolve(stringFlag(flags, "out") ?? resolve(DEPLOYMENT_DIR, `endpoints.${stage}.json`));
  const config = await loadRegions();
  const regions = enabledRegions(config);
  const result = await collectEndpoints({ stage, regions, dryRun });

  if (!dryRun) {
    await mkdir(dirname(outPath), { recursive: true });
    await writeFile(outPath, JSON.stringify(result.file, null, 2) + "\n", "utf8");
    console.log(`\nWrote ${result.file.nodes.length} endpoint(s) to ${outPath}`);
    if (result.failures.length > 0) {
      console.error(`Failed regions: ${result.failures.map((f) => f.region).join(", ")}`);
      process.exitCode = 1;
    }
  } else {
    console.log("Dry run: no AWS commands were executed and no file was written.");
  }
}

if (isMain(import.meta.url)) {
  await main();
}
