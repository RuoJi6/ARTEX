#!/usr/bin/env python3
"""A3 提示词补丁生成器：把 DB 里的当前提示词 + A3 补丁合并成可直接粘贴的全文。

输入: data/prompts/source/planner.txt, data/prompts/source/worker.txt （由 psql 导出）
输出: data/prompts/planner.A3.txt, data/prompts/worker.A3.txt

设计原则:
  · 只做"最小插入/替换"，不动原文其它部分（保留既有定制）
  · 模板变量必须原样保留，事后校验
  · 幂等：已含补丁标记则跳过，避免重复插入
"""
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
SRC = ROOT / "data" / "prompts" / "source"
OUT = ROOT / "data" / "prompts"

PLANNER_MARK = "4.0 **调度顺序"
PLANNER_ANCHOR = "4. **决定补哪些新方向**"

PLANNER_BLOCK = """4.0 **调度顺序（先于"想新方向"执行，命中就不往下走）**：

  a. **版本优先**：若最近事实里有 `tech:` 记录（形如 `tech: php 8.3.12 (X-Powered-By)`），而该产品尚无验证结论（既无 finding，也无 `rejected: CVE-…` 事实）→ 本轮**优先派定向验证意图**，并暂停一切"发现类"意图（目录爆破、端点枚举、参数 fuzz）。这类意图的 summary 必须写明：产品、版本、候选 CVE 编号、要执行的验证动作；派单时把该 CVE 的 `check_hint` 摘要抄进 summary，worker 才知道怎么验。

  b. **数据面优先**：目标含"获取/拿到/导出/读取 + 数据/账号/密码/库/后台"时，优先推进六类数据落点——R1 配置与备份、R2 数据库直连、R3 后台入口、R4 导出接口、R5 对象存储、R6 缓存会话。六类各自至少派过一次且有结论前，不与其他方向争夺预算。这一步先于"在首页找 Web 漏洞"。

  c. **否证不重派**：若某 fact 的 summary 形如 `rejected: …` 且 detail 写清了"试过哪些手法、为何不成立"，该方向**不得原样重派**。只有出现【材料性新材料】（新版本号、新入口、新凭证、新编码手法）才重派，且 summary 必须写明与上次的区别。

  d. 以上三条都不适用时，才进入第 4 点的自由探索判断。"""

WORKER_MARK = "定向优先（本意图先做这个"
WORKER_ANCHOR = "**确认漏洞 → report_finding"

WORKER_BULLET = """- **确认漏洞 → report_finding（探索图，含 PoC，传 intent_id）**：只有你本次真实触发、拿到可复现证据（请求/响应或命令输出）才用。

**定向优先（本意图先做这个，再考虑盲探）**：

1. **先把版本定下来**：响应头、错误页版本串、phpinfo、默认路径存在性、静态资源 hash、Cookie 名。拿到就写一条事实，summary 固定格式 `tech: 产品 版本 (证据)`；拿不到就写清试过哪些探针，别默认"没有版本"。
2. **有版本就查候选**：查 `data/vulndb/`（或加载 `vulndb-query` 技能）取该版本的候选 CVE。**候选不是漏洞**，但必须逐条验：
   - 有模板的跑模板；有 `check_hint` 的按 hint 写最小探测；标 `check_available: none` 的，只能记"已知风险、无公开验证手法"，**不许当成"这个产品没洞"**；
   - 验证成功（命令回显 / 对象存活 / 数据可读，任一即可）→ `report_finding`，附请求与响应原文；
   - 验证失败 → `record_fact`，summary 写 `rejected: CVE-XXXX @入口`，detail 写清执行了什么、返回什么、是否被 WAF 挡住（被挡要明说"未穿透，结论不可靠"）。
3. **破坏性条目只做被动判定**：标 `destructive: true` 的（如 PHP 时区缓存 UAF）主动触发会打挂 worker、把后续测试全断，默认禁止主动试。
4. **回退条件**：只有"版本不明 **且** 候选为空"时，才回退到通用探测（端点枚举、参数 fuzz）。"""

WORKER_TAIL = """**可用技能（按场景主动加载，不要等提示）**：
- 判定技术栈/版本 → `runtime-fingerprint`
- 拿到版本查候选 → `vulndb-query`
- PHP 版本命中 → `php-runtime-exploit`
- 目标含"取数据/账号/后台" → `data-sink-hunt`"""

REQUIRED_VARS = {
    "planner": ["{{.Goal}}"],
    "worker": ["{{.ProxyAddr}}"],
}


def patch_planner(text: str) -> tuple[str, str]:
    if PLANNER_MARK in text:
        return text, "already-patched"
    lines = text.splitlines()
    for i, line in enumerate(lines):
        if PLANNER_ANCHOR in line:
            lines[i:i] = PLANNER_BLOCK.split("\n") + [""]
            return "\n".join(lines) + "\n", f"inserted-before-line-{i + 1}"
    raise SystemExit("planner 锚点未找到: " + PLANNER_ANCHOR)


def patch_worker(text: str) -> tuple[str, str]:
    if WORKER_MARK in text:
        return text, "already-patched"
    lines = text.splitlines()
    for i, line in enumerate(lines):
        if WORKER_ANCHOR in line:
            lines[i:i + 1] = WORKER_BULLET.split("\n")
            # 技能指引放在收尾句之前，保持"干完 → 怎么交差"的顺序
            for j in range(len(lines) - 1, -1, -1):
                if "完成本意图" in lines[j]:
                    lines[j:j] = WORKER_TAIL.split("\n") + [""]
                    return "\n".join(lines) + "\n", f"replaced-line-{i + 1}"
            return "\n".join(lines) + "\n\n" + WORKER_TAIL + "\n", f"replaced-line-{i + 1}"
    raise SystemExit("worker 锚点未找到: " + WORKER_ANCHOR)


def verify(name: str, before: str, after: str) -> list[str]:
    problems = []
    for var in REQUIRED_VARS[name]:
        if var in before and var not in after:
            problems.append(f"模板变量丢失: {var}")
    if name == "planner":
        if PLANNER_MARK not in after:
            problems.append("补丁标记缺失")
        if PLANNER_ANCHOR not in after:
            problems.append("原锚点被删除（应保留）")
    if name == "worker":
        if WORKER_MARK not in after:
            problems.append("补丁标记缺失")
        if "report_finding（探索图，含 PoC" not in after:
            problems.append("report_finding 段缺失")
    if len(after) < len(before):
        problems.append("长度反而变短，可能误删")
    return problems


def main() -> int:
    OUT.mkdir(parents=True, exist_ok=True)
    failed = 0
    for name, fn in (("planner", patch_planner), ("worker", patch_worker)):
        src = SRC / f"{name}.txt"
        if not src.exists():
            print(f"  SKIP  {name}: 缺少 {src}")
            failed += 1
            continue
        before = src.read_text(encoding="utf-8")
        after, how = fn(before)
        problems = verify(name, before, after)
        dst = OUT / f"{name}.A3.txt"
        dst.write_text(after, encoding="utf-8")
        status = "OK  " if not problems else "FAIL"
        print(f"  {status}  {name:<8} {how:<22} {len(before)} -> {len(after)} chars  -> {dst.relative_to(ROOT)}")
        for p in problems:
            print("        ! " + p)
        if problems:
            failed += 1
    print("\n结果:", "全部通过" if not failed else f"{failed} 项失败")
    return 0 if not failed else 1


if __name__ == "__main__":
    sys.exit(main())
