const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const ts = require("typescript");

const compiled = ts.transpileModule(fs.readFileSync(path.join(__dirname, "finding-label.ts"), "utf8"), {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS },
}).outputText;

function load() {
  const mod = { exports: {} };
  vm.runInNewContext(compiled, { exports: mod.exports, module: mod, require, console });
  return mod.exports;
}

test("finding labels are unified as '#id name'", () => {
  const { findingDisplayId, findingDisplayName } = load();

  // 优先用独立 findings 表的行 id。
  assert.equal(findingDisplayId({ id: "88", finding_id: "12" }), "12");
  assert.equal(findingDisplayName({ id: "88", finding_id: "12", name: "越权访问" }), "#12 越权访问");

  // 旧节点没有 finding_id 时回退到节点 id。
  assert.equal(findingDisplayName({ id: "88", name: "越权访问" }), "#88 越权访问");

  // 名称为空时回退到漏洞类别,再回退到占位文案。
  assert.equal(findingDisplayName({ id: "12", finding_id: "12", vulnclass: "SQL 注入" }), "#12 SQL 注入");
  assert.equal(findingDisplayName({ id: "12", finding_id: "12" }, "未分类"), "#12 未分类");

  // 摘要只在显式允许时参与回退。
  assert.equal(findingDisplayName({ id: "12", finding_id: "12", summary: "摘要" }, "未分类"), "#12 未分类");
  assert.equal(findingDisplayName({ id: "12", finding_id: "12", summary: "摘要" }, "未分类", true), "#12 摘要");

  // 编号与名称之间统一用一个空格分隔。
  const label = findingDisplayName({ id: "12", finding_id: "12", name: "越权访问" });
  assert.match(label, /^#\d+ .+$/);
});

test("every finding-name surface uses the shared label helper", () => {
  const surfaces = [
    "app/(main)/function/findings/_components/findings-table.tsx",
    "app/(main)/function/findings/detail/page.tsx",
    "app/(main)/function/findings/page.tsx",
    "app/(main)/function/tasks/detail/_tabs/findings-tab.tsx",
    "app/(main)/function/tasks/detail/_tabs/retests-tab.tsx",
    "app/(main)/dashboard/page.tsx",
    "components/finding-case-list.tsx",
    "components/link-traffic-dialog.tsx",
  ];
  for (const rel of surfaces) {
    const source = fs.readFileSync(path.join(__dirname, "..", rel), "utf8");
    assert.ok(source.includes("findingDisplayName"), `${rel} 缺少 findingDisplayName`);
    // 不允许再出现「名称 || 类别」这种没有编号的裸名称拼接。
    // (i18n 模板自带 #编号 时允许传裸名称,例如「已选漏洞：#{{v0}} {{v1}}」。)
    assert.doesNotMatch(source, /\{\s*[A-Za-z_$][\w.$]*\.name\s*\|\|/, `${rel} 仍有裸名称拼接`);
  }
});
