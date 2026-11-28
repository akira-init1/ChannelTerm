import Ajv from "ajv";
import { lstat, readFile, readdir } from "node:fs/promises";
import { join } from "node:path";

// Only geometric SVG markup is embedded. Unsupported artwork gets the terminal icon.
export function safeLogo(svg) {
  const element =
    /<\/?(?:svg|g|path|rect|circle|ellipse|line|polyline|polygon)(?:\s+(?:xmlns="http:\/\/www\.w3\.org\/2000\/svg"|(?:viewBox|d|points|x|y|x1|x2|y1|y2|cx|cy|rx|ry|r|width|height|fill|stroke|stroke-width|stroke-linecap|stroke-linejoin|fill-rule|opacity)="[a-zA-Z0-9#., +%-]+"))*\s*\/?>/gy;
  const input = svg.trim();
  if (
    input.length > 32768 ||
    !input.startsWith("<svg ") ||
    !input.endsWith("</svg>")
  )
    return false;
  let pos = 0;
  while (pos < input.length) {
    element.lastIndex = pos;
    if (!element.test(input)) return false;
    pos = element.lastIndex;
    while (pos < input.length && /\s/.test(input[pos])) pos++;
  }
  return true;
}
async function regularFile(path, limit) {
  const meta = await lstat(path);
  if (!meta.isFile() || meta.size > limit)
    throw Error("Invalid built-in registry file");
  return readFile(path, "utf8");
}
export async function loadRegistry(root) {
  const validate = new Ajv({ allowUnionTypes: true }).compile(
    JSON.parse(await regularFile(join(root, "schema.json"), 32768)),
  );
  const fallback = await regularFile(join(root, "default.svg"), 32768);
  if (!safeLogo(fallback)) throw Error("Invalid default terminal icon");
  const dataURL = (svg) =>
    "data:image/svg+xml;base64," + Buffer.from(svg).toString("base64");
  const agents = [];
  for (const dir of await readdir(root, { withFileTypes: true })) {
    if (!dir.isDirectory()) continue;
    const path = join(root, dir.name);
    const entry = JSON.parse(
      await regularFile(join(path, "agent.json"), 16384),
    );
    if (!validate(entry) || entry.id !== dir.name)
      throw Error("Invalid agent definition in " + dir.name);
    const { auth, operations, commands, status, probe } = entry;
    const match = JSON.stringify({ ...status?.match, ...status?.bearerMatch });
    if (
      (entry.replaceInPlace && !operations.includes("register")) ||
      !!status !== !!(commands.status || status?.config) ||
      (commands.status && status?.config) ||
      (!!operations.length && (!status || !auth.length)) ||
      !!probe !== !!commands.probe ||
      (probe &&
        (!status ||
          (probe.format === "json") !== !!probe.rows ||
          !Object.values(probe.match).includes("{{url}}"))) ||
      (operations.includes("remove") && !commands.remove) ||
      (operations.includes("register") &&
        ((auth.includes("none") && !commands.register) ||
          (auth.some((a) => a !== "none") && !commands.registerBearer))) ||
      (operations.includes("register") &&
        auth.includes("bearer-env") &&
        (!commands.registerBearer?.some((arg) =>
          /\{\{token_env(?:_ref)?\}\}/.test(arg),
        ) ||
          commands.registerBearer.some((arg) => arg.includes("{{token}}")) ||
          !/\{\{token_env(?:_ref)?\}\}/.test(match))) ||
      (auth.includes("bearer-header") &&
        (!commands.registerBearer?.some((arg) => arg.includes("{{token}}")) ||
          !match.includes("{{token}}"))) ||
      (status && !Object.values(status.match).includes("{{url}}")) ||
      Object.entries(commands).some(
        ([key, args]) =>
          args.some((arg) => arg.includes("{{token}}")) &&
          (key !== "registerBearer" || !auth.includes("bearer-header")),
      )
    )
      throw Error("Inconsistent agent capabilities in " + dir.name);
    let logo = fallback;
    if (entry.logo) {
      try {
        const svg = await regularFile(join(path, entry.logo), 32768);
        if (safeLogo(svg)) logo = svg;
      } catch {
        // Optional artwork never prevents a validated agent from loading.
      }
    }
    agents.push({ ...entry, logo: dataURL(logo) });
  }
  return { agents, defaultLogo: dataURL(fallback) };
}
