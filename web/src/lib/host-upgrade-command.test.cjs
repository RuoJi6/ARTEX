const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const ts = require("typescript");

function loadModule() {
  const filename = path.resolve(__dirname, "host-upgrade-command.ts");
  const compiled = ts.transpileModule(fs.readFileSync(filename, "utf8"), {
    compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS },
  }).outputText;
  const exports = {};
  vm.runInNewContext(compiled, { exports, URL, Set, Number }, { filename });
  return exports;
}

const { buildDockerHostUpgradeCommand, shellSingleQuote, validateUpdateProxy } = loadModule();

test("floating deployTag (empty or latest) generates bare ./update.sh --upgrade", () => {
  for (const deployTag of [undefined, null, "", "  ", "latest", "LATEST"]) {
    const res = buildDockerHostUpgradeCommand({ deployTag, latestVersion: "v0.3.38", proxy: "" });
    assert.equal(res.command, "./update.sh --upgrade");
    assert.equal(res.pinnedTag, null);
    assert.equal(res.targetTag, null);
    assert.equal(res.proxyError, null);
  }
});

test("pinned deployTag appends --tag with latest release or fallback latest", () => {
  const withLatest = buildDockerHostUpgradeCommand({
    deployTag: "v0.3.37",
    latestVersion: "v0.3.38",
    proxy: "",
  });
  assert.equal(withLatest.command, "./update.sh --upgrade --tag v0.3.38");
  assert.equal(withLatest.pinnedTag, "v0.3.37");
  assert.equal(withLatest.targetTag, "v0.3.38");

  const withoutLatest = buildDockerHostUpgradeCommand({
    deployTag: "v0.3.37",
    latestVersion: "",
    proxy: "",
  });
  assert.equal(withoutLatest.command, "./update.sh --upgrade --tag latest");
  assert.equal(withoutLatest.pinnedTag, "v0.3.37");
  assert.equal(withoutLatest.targetTag, "latest");

  const unsafeLatest = buildDockerHostUpgradeCommand({
    deployTag: "v0.3.37",
    latestVersion: "v0.3.38; touch /tmp/pwn",
    proxy: "",
  });
  assert.equal(unsafeLatest.command, "./update.sh --upgrade --tag latest");
});

test("valid update proxy is single-quoted into HTTP_PROXY / HTTPS_PROXY / ALL_PROXY prefix", () => {
  const res = buildDockerHostUpgradeCommand({
    deployTag: "latest",
    latestVersion: "v0.3.38",
    proxy: " http://127.0.0.1:7897 ",
  });
  assert.equal(
    res.command,
    "HTTP_PROXY='http://127.0.0.1:7897' HTTPS_PROXY='http://127.0.0.1:7897' ALL_PROXY='http://127.0.0.1:7897' ./update.sh --upgrade",
  );
  assert.equal(res.proxy, "http://127.0.0.1:7897");
  assert.equal(res.proxyError, null);

  const socks = buildDockerHostUpgradeCommand({
    deployTag: "v0.3.37",
    latestVersion: "v0.3.38",
    proxy: "socks5h://user:p'w@10.0.0.2:1080",
  });
  assert.equal(socks.proxyError, null);
  assert.equal(shellSingleQuote("a'b"), "'a'\\''b'");
  assert.ok(socks.command.startsWith("HTTP_PROXY='socks5h://user:p'\\''w@10.0.0.2:1080' "));
  assert.ok(socks.command.endsWith("./update.sh --upgrade --tag v0.3.38"));
});

test("invalid proxy values are rejected and never embedded into the shell command", () => {
  for (const bad of [
    "127.0.0.1:7897",
    "ftp://127.0.0.1:21",
    "http://127.0.0.1:65536",
    "http://127.0.0.1:",
    "http://127.0.0.1:7897/path",
    "http://127.0.0.1:7897?a=1",
    "http://127.0.0.1:7897; rm -rf /",
  ]) {
    assert.notEqual(validateUpdateProxy(bad), null, bad);
    const res = buildDockerHostUpgradeCommand({ deployTag: "", latestVersion: "v0.3.38", proxy: bad });
    assert.notEqual(res.proxyError, null, bad);
    assert.equal(res.command, "./update.sh --upgrade");
  }
});
