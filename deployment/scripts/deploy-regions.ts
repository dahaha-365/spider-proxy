import {
  DEPLOYMENT_DIR,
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

export type RegionAction = "deploy" | "remove";

export interface RegionActionResult {
  region: string;
  ok: boolean;
  exitCode: number;
  command: string[];
  output: string;
}

export interface RunRegionActionOptions {
  action: RegionAction;
  stage: string;
  regions: RegionConfig[];
  runner?: CommandRunner;
  dryRun?: boolean;
  cwd?: string;
  env?: Record<string, string | undefined>;
  serverlessBin?: string;
  extraArgs?: string[];
  log?: (line: string) => void;
}

/**
 * Runs a Serverless action sequentially for each region. Failures are recorded
 * per region and never overwrite the results of regions that succeeded.
 */
export async function runRegionAction(options: RunRegionActionOptions): Promise<RegionActionResult[]> {
  const runner = options.runner ?? defaultRunner;
  const bin = options.serverlessBin ?? process.env.SERVERLESS_BIN ?? "serverless";
  const cwd = options.cwd ?? DEPLOYMENT_DIR;
  const log = options.log ?? ((line: string) => console.log(line));
  const results: RegionActionResult[] = [];

  for (const region of options.regions) {
    const args = [options.action, "--stage", options.stage, "--region", region.id, ...(options.extraArgs ?? [])];
    const command = [bin, ...args];
    log(`[${options.action}] ${region.id}: ${formatCommand(bin, args)}`);

    if (options.dryRun) {
      results.push({ region: region.id, ok: true, exitCode: 0, command, output: "(dry run)" });
      continue;
    }

    const result = await runner(bin, args, { cwd, env: options.env });
    const ok = result.exitCode === 0;
    const output = (result.stdout + (result.stderr ? (result.stdout ? "\n" : "") + result.stderr : "")).trim();
    results.push({ region: region.id, ok, exitCode: result.exitCode, command, output });
    log(`[${options.action}] ${region.id}: ${ok ? "OK" : `FAILED (exit ${result.exitCode})`}`);
    if (!ok && output) log(output);
  }

  return results;
}

function printSummary(action: RegionAction, results: RegionActionResult[]): void {
  const succeeded = results.filter((r) => r.ok).map((r) => r.region);
  const failed = results.filter((r) => !r.ok).map((r) => r.region);
  console.log(`\n${action} summary: ${succeeded.length} succeeded, ${failed.length} failed`);
  if (succeeded.length > 0) console.log(`  succeeded: ${succeeded.join(", ")}`);
  if (failed.length > 0) console.log(`  failed:    ${failed.join(", ")}`);
}

async function main(): Promise<void> {
  const { flags } = parseCliArgs(process.argv.slice(2));
  const stage = stringFlag(flags, "stage") ?? process.env.STAGE ?? "dev";
  const onlyRegion = stringFlag(flags, "region");
  const dryRun = boolFlag(flags, "dry-run");
  const config = await loadRegions();
  let regions = enabledRegions(config);
  if (onlyRegion) {
    regions = regions.filter((r) => r.id === onlyRegion);
    if (regions.length === 0) {
      console.error(`Region "${onlyRegion}" is not enabled in deployment/config/regions.yaml`);
      process.exitCode = 1;
      return;
    }
  }
  if (regions.length === 0) {
    console.error("No enabled regions found in deployment/config/regions.yaml");
    process.exitCode = 1;
    return;
  }
  if (dryRun) {
    console.log(`Dry run: ${regions.length} region(s) for stage ${stage}`);
  }
  const results = await runRegionAction({ action: "deploy", stage, regions, dryRun });
  printSummary("deploy", results);
  if (results.some((r) => !r.ok)) process.exitCode = 1;
}

if (isMain(import.meta.url)) {
  await main();
}
