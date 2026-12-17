import { readFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { execa } from "execa";
import YAML from "yaml";

export const DEPLOYMENT_DIR = resolve(dirname(fileURLToPath(import.meta.url)), "..");
export const REPO_ROOT = resolve(DEPLOYMENT_DIR, "..");
export const SERVICE_NAME = "spider-proxy-next";

export interface RegionConfig {
  id: string;
  enabled: boolean;
  priority: number;
  tags: string[];
}

export interface RegionsFile {
  version: number;
  regions: RegionConfig[];
}

export interface EnvironmentConfig {
  name: string;
  legacyEnabled: boolean;
  logLevel: string;
  corsOrigins: string[];
  logRetentionDays: number;
}

export interface EnvironmentsFile {
  version: number;
  environments: Record<string, EnvironmentConfig>;
}

export async function loadRegions(baseDir: string = DEPLOYMENT_DIR): Promise<RegionsFile> {
  const raw = await readFile(resolve(baseDir, "config/regions.yaml"), "utf8");
  return YAML.parse(raw) as RegionsFile;
}

export async function loadEnvironments(baseDir: string = DEPLOYMENT_DIR): Promise<EnvironmentsFile> {
  const raw = await readFile(resolve(baseDir, "config/environments.yaml"), "utf8");
  return YAML.parse(raw) as EnvironmentsFile;
}

/** Enabled regions ordered by priority descending, then id ascending. */
export function enabledRegions(file: RegionsFile): RegionConfig[] {
  return file.regions
    .filter((r) => r.enabled)
    .slice()
    .sort((a, b) => b.priority - a.priority || a.id.localeCompare(b.id));
}

export interface CliArgs {
  flags: Record<string, string | boolean>;
  positional: string[];
}

export function parseCliArgs(argv: string[]): CliArgs {
  const flags: Record<string, string | boolean> = {};
  const positional: string[] = [];
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]!;
    if (arg.startsWith("--")) {
      const eq = arg.indexOf("=");
      if (eq >= 0) {
        flags[arg.slice(2, eq)] = arg.slice(eq + 1);
      } else {
        const key = arg.slice(2);
        const next = argv[i + 1];
        if (next !== undefined && !next.startsWith("--")) {
          flags[key] = next;
          i++;
        } else {
          flags[key] = true;
        }
      }
    } else {
      positional.push(arg);
    }
  }
  return { flags, positional };
}

export function stringFlag(flags: Record<string, string | boolean>, name: string): string | undefined {
  const v = flags[name];
  return typeof v === "string" ? v : undefined;
}

export function boolFlag(flags: Record<string, string | boolean>, name: string): boolean {
  const v = flags[name];
  return v === true || v === "true" || v === "1";
}

export interface RunnerResult {
  exitCode: number;
  stdout: string;
  stderr: string;
}

export type CommandRunner = (
  command: string,
  args: string[],
  options?: { cwd?: string; env?: Record<string, string | undefined> },
) => Promise<RunnerResult>;

export const defaultRunner: CommandRunner = async (command, args, options) => {
  try {
    const result = await execa(command, args, {
      cwd: options?.cwd,
      env: { ...process.env, ...(options?.env ?? {}) },
      reject: false,
      all: false,
    });
    return {
      exitCode: typeof result.exitCode === "number" ? result.exitCode : 1,
      stdout: typeof result.stdout === "string" ? result.stdout : "",
      stderr: typeof result.stderr === "string" ? result.stderr : "",
    };
  } catch (err) {
    return { exitCode: 1, stdout: "", stderr: err instanceof Error ? err.message : String(err) };
  }
};

export function isMain(metaUrl: string): boolean {
  const entry = process.argv[1];
  if (!entry) return false;
  return pathToFileURL(resolve(entry)).href === metaUrl;
}

export function shellQuote(value: string): string {
  return /^[A-Za-z0-9_./:=@%+,-]+$/.test(value) ? value : "'" + value.replace(/'/g, "'\\''") + "'";
}

export function formatCommand(command: string, args: string[]): string {
  return [command, ...args].map(shellQuote).join(" ");
}
