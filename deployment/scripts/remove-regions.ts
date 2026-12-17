import {
  boolFlag,
  defaultRunner,
  enabledRegions,
  isMain,
  loadRegions,
  parseCliArgs,
  stringFlag,
  type CommandRunner,
  type RegionConfig,
} from "./lib";
import { runRegionAction, type RegionActionResult } from "./deploy-regions";

export async function removeRegions(options: {
  stage: string;
  regions: RegionConfig[];
  runner?: CommandRunner;
  dryRun?: boolean;
  env?: Record<string, string | undefined>;
}): Promise<RegionActionResult[]> {
  return runRegionAction({
    action: "remove",
    stage: options.stage,
    regions: options.regions,
    runner: options.runner ?? defaultRunner,
    dryRun: options.dryRun,
    env: options.env,
  });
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
  const results = await removeRegions({ stage, regions, dryRun });
  const failed = results.filter((r) => !r.ok);
  console.log(`\nremove summary: ${results.length - failed.length} succeeded, ${failed.length} failed`);
  if (failed.length > 0) {
    console.log(`  failed: ${failed.map((r) => r.region).join(", ")}`);
    process.exitCode = 1;
  }
}

if (isMain(import.meta.url)) {
  await main();
}
