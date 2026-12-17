import { build } from "esbuild";

await build({
  entryPoints: ["src/handler.ts", "src/health.ts", "src/capabilities.ts"],
  bundle: true,
  platform: "node",
  target: "node24",
  format: "cjs",
  outdir: "dist",
  outExtension: { ".js": ".cjs" },
  sourcemap: false,
  logLevel: "info",
});
