import { closeSync, mkdirSync, mkdtempSync, openSync } from "node:fs";
import { resolve } from "node:path";
import { spawnSync } from "node:child_process";

// One build, six fresh profiles and Hosts, a separate log for every run.
mkdirSync("test-results", { recursive: true });
const directory = mkdtempSync(resolve("test-results/stability-"));
for (const mode of ["production", "development"]) {
  for (let round = 1; round <= 3; round++) {
    const file = resolve(directory, `${mode}-${round}.log`);
    const log = openSync(file, "wx", 0o600);
    console.log(`Starting ${mode} ${round}/3: ${file}`);
    try {
      const args = ["--import", "tsx", "scripts/test-desktop.mjs"];
      if (mode === "development") args.push("--dev");
      const result = spawnSync(process.execPath, args, {
        stdio: ["ignore", log, log],
        env: { ...process.env, CHANNELTERM_DESKTOP_GATE: "1" },
      });
      if (result.error) throw result.error;
      if (result.status !== 0)
        throw new Error(
          `${mode} ${round}/3 failed (code=${result.status}, signal=${result.signal}). See ${file}`,
        );
    } finally {
      closeSync(log);
    }
    console.log(`PASS ${mode} ${round}/3`);
  }
}
