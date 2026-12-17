import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";

const here = dirname(fileURLToPath(import.meta.url));
export const PACKAGE_ROOT = resolve(here, "..");
export const REPO_ROOT = resolve(here, "../../..");

export function repoFile(...parts: string[]): string {
  return resolve(REPO_ROOT, ...parts);
}

export function readJson(...parts: string[]): any {
  return JSON.parse(readFileSync(repoFile(...parts), "utf8"));
}

export function readText(...parts: string[]): string {
  return readFileSync(repoFile(...parts), "utf8");
}

export type TestFn = () => void | Promise<void>;

interface RegisteredTest {
  name: string;
  fn: TestFn;
}

const registry: RegisteredTest[] = [];

export function test(name: string, fn: TestFn): void {
  registry.push({ name, fn });
}

export async function runTests(): Promise<{ passed: number; failed: number }> {
  let passed = 0;
  let failed = 0;
  for (const item of registry) {
    try {
      await item.fn();
      passed += 1;
      console.log("  ok   " + item.name);
    } catch (err) {
      failed += 1;
      console.error("  FAIL " + item.name);
      console.error(err instanceof Error ? (err.stack ?? err.message) : String(err));
    }
  }
  console.log("\n" + String(passed) + " passed, " + String(failed) + " failed");
  return { passed, failed };
}
