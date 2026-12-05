import { readFile, writeFile } from "node:fs/promises";
import { formatter } from "@lingui/format-po";
import { locales } from "../src/shared/menus.ts";

const prefix = "activityMonitor.";
const parser = formatter();
const catalogs = {};
const target = new URL(
  "../../../internal/cli/command/agent_activity_catalog.json",
  import.meta.url,
);

for (const locale of locales) {
  const source = new URL(
    `../src/locales/${locale}/messages.po`,
    import.meta.url,
  );
  const entries = Object.entries(parser.parse(await readFile(source, "utf8")))
    .filter(([id, entry]) => id.startsWith(prefix) && !entry.obsolete)
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
  catalogs[locale] = Object.fromEntries(
    entries.map(([id, entry]) => {
      if (!entry.translation?.trim())
        throw new Error(`Missing ${locale} ${id}`);
      return [id.slice(prefix.length), entry.translation];
    }),
  );
}

const expected = Object.keys(catalogs.en).join("\n");
if (
  !expected ||
  Object.values(catalogs).some((c) => Object.keys(c).join("\n") !== expected)
)
  throw new Error("Agent Activity catalogs differ by locale");
const output = JSON.stringify(catalogs, null, 2) + "\n";
if (process.argv.includes("--check")) {
  const existing = (await readFile(target, "utf8")).replaceAll("\r\n", "\n");
  if (existing !== output)
    throw new Error(
      "Run npm run i18n:export-activity to update the Go catalog",
    );
} else {
  await writeFile(target, output);
}
