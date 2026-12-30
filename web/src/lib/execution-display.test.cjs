const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const ts = require("typescript");

const compiled = ts.transpileModule(fs.readFileSync(path.join(__dirname, "execution-display.ts"), "utf8"), {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS },
}).outputText;

const mod = {};
vm.runInNewContext(compiled, {
  exports: mod,
  require: (id) => {
    throw new Error(`Unexpected runtime import: ${id}`);
  },
});
const { toolErrorSummary } = mod;

// Identity translator: the returned string is the mapped i18n key.
const t = (key) => key;

test("toolErrorSummary maps egress, proxy and network failures to reason labels", () => {
  const cases = [
    ['Error fetching URL: invalid proxy URL: parse "http://%zz": invalid URL escape', "chatUI.errorReason.proxyConfig"],
    [
      'Error fetching URL: Get "https://example.com/": proxyconnect tcp: dial tcp 127.0.0.1:7890: connectex: No connection could be made because the target machine actively refused it.',
      "chatUI.errorReason.proxy",
    ],
    ['Error fetching URL: Get "https://x/": socks connect tcp 127.0.0.1:1080->x: Connection refused', "chatUI.errorReason.proxy"],
    ['Error fetching URL: destination blocked by ARTEX egress policy: loopback', "chatUI.errorReason.blocked"],
    ['Error fetching URL: Get "https://x/": dial tcp: lookup nope.invalid: no such host', "chatUI.errorReason.dns"],
    ["dial tcp 1.2.3.4:443: connectex: A socket operation was attempted to an unreachable network.", "chatUI.errorReason.unreachable"],
    ["dial tcp 1.2.3.4:443: connectex: No connection could be made because the target machine actively refused it.", "chatUI.errorReason.refused"],
    ["read tcp 10.0.0.2:5000->1.2.3.4:443: wsarecv: An existing connection was forcibly closed by the remote host.", "chatUI.errorReason.reset"],
    ["tls: failed to verify certificate: x509: certificate signed by unknown authority", "chatUI.errorReason.tls"],
    ["Get \"https://x/\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)", "chatUI.errorReason.timeout"],
  ];
  for (const [summary, want] of cases) {
    assert.equal(toolErrorSummary(summary, t), want, summary);
  }
});

test("toolErrorSummary falls back to the stripped first line for other failures", () => {
  assert.equal(toolErrorSummary("Error: exit status 2\nmore output", t), "exit status 2");
  assert.equal(toolErrorSummary('Error fetching URL: Get "https://x/": something odd', t), "something odd");
  assert.equal(toolErrorSummary("", t), "");
});
