import assert from "node:assert/strict";
import test from "node:test";
import {
  agentConfig,
  agentConfigFormats,
  isAgentHandoffRequest,
  validAgentHandoffName,
} from "../src/shared/agent-handoff";

const endpoint = "http://127.0.0.1:37099/mcp";
const handoff = "b6505a19-d798-41ae-a8d6-dbca9a1c3a50";

test("handoff IPC admits bounded intent and excludes credential and file path input", () => {
  assert.ok(
    isAgentHandoffRequest({ action: "issue", endpoint, name: "私有 Agent" }),
  );
  assert.ok(
    isAgentHandoffRequest({ action: "saveConfig", handoff, format: "YAML" }),
  );
  for (const request of [
    { action: "issue", endpoint, name: "  " },
    { action: "issue", endpoint, name: "agent", agent_type: "codex" },
    { action: "reveal", handoff },
    { action: "saveConfig", handoff, format: "unknown" },
    { action: "saveConfig", handoff, format: "JSON", path: "existing.json" },
    { action: "copyToken", handoff, token: "fake-token" },
  ])
    assert.equal(isAgentHandoffRequest(request), false);
  assert.ok(validAgentHandoffName("界".repeat(42) + "é"));
  assert.equal(validAgentHandoffName("界".repeat(43)), false);
  assert.equal(validAgentHandoffName("my\nagent"), false);
  assert.equal(validAgentHandoffName("my\ud800agent"), false);
});

test("all four configuration examples use the same address and selected credential", () => {
  const fake = "disposable-test-token";
  assert.deepEqual(JSON.parse(agentConfig(endpoint, "JSON", fake)), {
    url: endpoint,
    headers: { Authorization: `Bearer ${fake}` },
  });
  assert.match(
    agentConfig(endpoint, "YAML", fake),
    /\nheaders:\n  Authorization:/,
  );
  assert.match(
    agentConfig(endpoint, "TOML", fake),
    /\n\[headers\]\nAuthorization =/,
  );
  assert.match(
    agentConfig(endpoint, "HTTP", fake),
    /^POST .*\/mcp\nAuthorization:/,
  );
  for (const format of agentConfigFormats) {
    assert.ok(
      agentConfig(endpoint, format).includes("Bearer <AGENT_CREDENTIAL>"),
    );
    const configuration = agentConfig(endpoint, format, fake);
    assert.ok(
      configuration.includes(endpoint) &&
        configuration.includes(`Bearer ${fake}`),
    );
    assert.ok(!configuration.includes("<AGENT_CREDENTIAL>"));
  }
});
