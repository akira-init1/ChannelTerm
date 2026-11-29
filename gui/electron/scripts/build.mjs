import { loadRegistry } from "./agent-registry.mjs";
import { build } from "esbuild";
import { build as buildRenderer } from "vite";
import { writeNotices } from "./notices.mjs";

export async function buildProcesses() {
  await build({
    entryPoints: ["src/main/index.ts"],
    define: {
      __AGENT_REGISTRY__: JSON.stringify(
        await loadRegistry("../../internal/init/mcp/registry"),
      ),
    },
    outfile: "dist/main/index.cjs",
    bundle: true,
    platform: "node",
    format: "cjs",
    external: ["electron"],
  });
  // A sandboxed preload cannot require arbitrary Node modules or ESM files.
  await build({
    entryPoints: ["src/preload/index.ts"],
    outfile: "dist/preload/index.cjs",
    bundle: true,
    platform: "node",
    format: "cjs",
    external: ["electron"],
  });
}

if (process.argv[1]?.endsWith("build.mjs")) {
  await buildProcesses();
  if (!process.argv.includes("--processes-only")) {
    await buildRenderer();
    await writeNotices();
  }
}
