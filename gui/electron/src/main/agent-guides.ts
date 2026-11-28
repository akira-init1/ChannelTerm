import { stat } from "node:fs/promises";
import { homedir } from "node:os";
import { dirname, isAbsolute, join } from "node:path";
import type { AgentReply } from "../shared/agents";
import type { Variables } from "./agent-status";

export interface AgentGuideDefinition {
  docs: string;
  configEnv: string;
  configDirectory: string;
  file: string;
  versions: Record<
    string,
    {
      docs: string;
      reason: "interactive" | "manual";
      section: string[];
      verify: string;
    }
  >;
}

export async function agentGuide(
  guide: AgentGuideDefinition,
  version: string | undefined,
  vars: Variables,
  env = process.env,
  home = homedir(),
): Promise<{ display: Extract<AgentReply, { kind: "guide" }>; docs: string }> {
  const rule = version && guide.versions[version.split(".")[0]!];
  if (!rule)
    return { display: { kind: "guide", reason: "version" }, docs: guide.docs };
  const explicit = env[guide.configEnv];
  const root = env.XDG_CONFIG_HOME;
  const directory = join(
    root && isAbsolute(root) ? root : join(home, ".config"),
    guide.configDirectory,
  );
  const file =
    explicit && isAbsolute(explicit)
      ? explicit
      : (await stat(join(directory, guide.file + "c")).then(
            (meta) => meta.isFile(),
            () => false,
          ))
        ? join(directory, guide.file + "c")
        : join(directory, guide.file);
  let config: Record<string, unknown> = {
    [vars.name]: {
      type: "remote",
      url: vars.url,
      oauth: false,
      ...(vars.token_env
        ? { headers: { Authorization: `Bearer {env:${vars.token_env}}` } }
        : {}),
    },
  };
  for (const key of [...rule.section].reverse()) config = { [key]: config };
  return {
    display: {
      kind: "guide",
      reason: rule.reason,
      file,
      config: JSON.stringify(config, null, 2),
      variable: vars.token_env || undefined,
      verify: rule.verify,
    },
    docs: rule.docs,
  };
}

// Fall back to an existing parent for a configuration directory not created yet.
export async function existingDirectory(file: string) {
  let directory = dirname(file);
  while (
    !(await stat(directory).then(
      (meta) => meta.isDirectory(),
      () => false,
    ))
  ) {
    const parent = dirname(directory);
    if (parent === directory) return;
    directory = parent;
  }
  return directory;
}
