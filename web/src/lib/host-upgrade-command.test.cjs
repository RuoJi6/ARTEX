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

const { buildDockerHostUpgradeCommand, normalizeReleaseTag, shellSingleQuote, validateUpdateProxy } = loadModule();

test("normalizeReleaseTag enforces v-prefixed official semver tags and rejects invalid or missing values", () => {
  assert.equal(normalizeReleaseTag("v0.3.38"), "v0.3.38");
  assert.equal(normalizeReleaseTag("0.3.38"), "v0.3.38");
  assert.equal(normalizeReleaseTag("  V1.2.3  "), "v1.2.3");
  for (const invalid of [
    undefined,
    null,
    "",
    "   ",
    "latest",
    "dev",
    "v0.3.38-rc.1",
    "0.3.38-2-gabc1234",
    "v0.03.38",
    "v0.3.38; touch /tmp/pwn",
  ]) {
    assert.equal(normalizeReleaseTag(invalid), null, String(invalid));
  }
});

test("floating deployTag (empty or latest) includes --tag with normalized latest official release", () => {
  for (const deployTag of [undefined, null, "", "  ", "latest", "LATEST"]) {
    const withV = buildDockerHostUpgradeCommand({ deployTag, latestVersion: "v0.3.38", proxy: "" });
    assert.equal(withV.command, "./update.sh --upgrade --tag v0.3.38");
    assert.equal(withV.baseCommand, "./update.sh --upgrade --tag v0.3.38");
    assert.equal(withV.pinnedTag, null);
    assert.equal(withV.targetTag, "v0.3.38");
    assert.equal(withV.proxyError, null);

    const withoutV = buildDockerHostUpgradeCommand({ deployTag, latestVersion: "0.3.38", proxy: "" });
    assert.equal(withoutV.command, "./update.sh --upgrade --tag v0.3.38");
    assert.equal(withoutV.targetTag, "v0.3.38");
  }
});

test("pinned deployTag uses latest official release instead of stale .env tag", () => {
  const res = buildDockerHostUpgradeCommand({
    deployTag: "v0.3.37",
    latestVersion: "0.3.38",
    proxy: "",
  });
  assert.equal(res.command, "./update.sh --upgrade --tag v0.3.38");
  assert.equal(res.baseCommand, "./update.sh --upgrade --tag v0.3.38");
  assert.equal(res.pinnedTag, "v0.3.37");
  assert.equal(res.targetTag, "v0.3.38");
});

test("missing or invalid latestVersion withholds copyable command instead of fabricating a tag", () => {
  for (const latestVersion of [undefined, null, "", "   ", "latest", "v0.3.38-rc.1", "v0.3.38; touch /tmp/pwn"]) {
    const floating = buildDockerHostUpgradeCommand({
      deployTag: "latest",
      latestVersion,
      proxy: "http://127.0.0.1:7897",
    });
    assert.equal(floating.command, null, String(latestVersion));
    assert.equal(floating.baseCommand, null, String(latestVersion));
    assert.equal(floating.targetTag, null, String(latestVersion));
    assert.equal(floating.pinnedTag, null, String(latestVersion));
    assert.equal(floating.proxy, "", String(latestVersion));
    assert.equal(floating.proxyError, null, String(latestVersion));

    const pinned = buildDockerHostUpgradeCommand({ deployTag: "v0.3.37", latestVersion, proxy: "" });
    assert.equal(pinned.command, null, String(latestVersion));
    assert.equal(pinned.targetTag, null, String(latestVersion));
    assert.equal(pinned.pinnedTag, "v0.3.37", String(latestVersion));
  }
});

test("valid update proxy is single-quoted before ./update.sh --upgrade --tag <latest>", () => {
  const res = buildDockerHostUpgradeCommand({
    deployTag: "latest",
    latestVersion: "v0.3.38",
    proxy: " http://127.0.0.1:7897 ",
  });
  assert.equal(
    res.command,
    "HTTP_PROXY='http://127.0.0.1:7897' HTTPS_PROXY='http://127.0.0.1:7897' ALL_PROXY='http://127.0.0.1:7897' ./update.sh --upgrade --tag v0.3.38",
  );
  assert.equal(res.proxy, "http://127.0.0.1:7897");
  assert.equal(res.proxyError, null);

  const socks = buildDockerHostUpgradeCommand({
    deployTag: "",
    latestVersion: "0.3.38",
    proxy: "socks5h://user:p'w@10.0.0.2:1080",
  });
  assert.equal(socks.proxyError, null);
  assert.equal(shellSingleQuote("a'b"), "'a'\\''b'");
  assert.equal(
    socks.command,
    "HTTP_PROXY='socks5h://user:p'\\''w@10.0.0.2:1080' HTTPS_PROXY='socks5h://user:p'\\''w@10.0.0.2:1080' ALL_PROXY='socks5h://user:p'\\''w@10.0.0.2:1080' ./update.sh --upgrade --tag v0.3.38",
  );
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
    assert.equal(res.command, "./update.sh --upgrade --tag v0.3.38");
    assert.equal(res.proxy, "");
  }

  const noLatestBadProxy = buildDockerHostUpgradeCommand({
    deployTag: "",
    latestVersion: "",
    proxy: "ftp://127.0.0.1:21",
  });
  assert.equal(noLatestBadProxy.command, null);
  assert.equal(noLatestBadProxy.proxyError, "invalid_scheme");
});
