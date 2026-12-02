import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { setupI18n } from "@lingui/core";
import { menuCatalogs } from "../src/locales/catalogs";
import {
  isAgentActivityRequest,
  isAgentActivitySnapshot,
  localizedActivityTool,
} from "../src/shared/agent-activity";
import { locales } from "../src/shared/menus";

test("every public tool has a localized description and unknown tools keep their names", () => {
  const source = readFileSync(
    new URL("../../../internal/mcp/tool_titles.go", import.meta.url),
    "utf8",
  );
  const names = Array.from(
    source.matchAll(/case "([^"]+)":/g),
    ([, name]) => name!,
  );
  assert.equal(names.length, 51);
  for (const locale of locales) {
    const i18n = setupI18n({ locale, messages: menuCatalogs });
    for (const name of names) {
      assert.notEqual(
        localizedActivityTool(name, (id) => i18n._(id)),
        name,
      );
    }
    assert.equal(
      localizedActivityTool("future_tool", (id) => i18n._(id)),
      "future_tool",
    );
  }
});

test("Agent activity validates the IPC allowlist and strips arbitrary Host response shapes", () => {
  const requestId = "01234567-abcd-abcd-abcd-0123456789ab";
  assert.ok(
    isAgentActivityRequest({
      requestId,
      status: "running",
      session_id: "board",
    }),
  );
  assert.equal(isAgentActivityRequest({ requestId, status: "online" }), false);
  assert.equal(isAgentActivityRequest({ requestId, token: "private" }), false);
  assert.equal(
    isAgentActivityRequest({ requestId, session_id: "x".repeat(513) }),
    false,
  );
  const started_at = "2026-01-01T00:01:00.112861Z";
  const running = {
    call_id: "CALL-test",
    agent_id: "CL-0123456789abcdef0123456789abcdef",
    display_name: "Operator fixture",
    tool_name: "terminal_read",
    started_at,
    duration_ms: 0,
    status: "running",
    operation_details: { requested_bytes: 4096 },
  };
  const snapshot = {
    observed_at: started_at,
    agents: [],
    running: [running],
    recent: [],
    uses: [],
  };
  assert.equal(isAgentActivitySnapshot(snapshot), true);
  const binding = {
    session_id: "fixture-session",
    channel_id: "CH-00000000000000000000000000000001",
  };
  const use = {
    agent_id: running.agent_id,
    session_id: binding.session_id,
    last_active_at: started_at,
  };
  assert.ok(
    isAgentActivitySnapshot({
      ...snapshot,
      running: [
        { ...running, ...binding },
        { ...running, session_id: binding.session_id },
      ],
      uses: [use, { ...use, ...binding }],
    }),
  );
  assert.equal(
    isAgentActivitySnapshot({
      ...snapshot,
      uses: [{ ...use, channel_id: binding.session_id }],
    }),
    false,
  );
  assert.equal(
    isAgentActivitySnapshot({ ...snapshot, access_token: "private" }),
    false,
  );
  assert.equal(
    isAgentActivitySnapshot({
      ...snapshot,
      running: [{ ...running, channel_id: "invented" }],
    }),
    false,
  );
  assert.equal(
    isAgentActivitySnapshot({
      ...snapshot,
      running: [{ ...running, operation_details: { command: "private" } }],
    }),
    false,
  );
});
