#!/usr/bin/env python3
"""A3b 修正补丁：把"版本优先"从独占式改为有配额、有退出阀的快车道。

针对上一版（已应用）的两处过度导向：
  1. planner 4.0-a 写了"暂停一切发现类意图" → 会让发现面长期饿死
  2. worker 顶部"定向优先"对所有意图生效 → 越权/上传类意图也会先去指纹

输入: data/prompts/source/{planner,worker}.txt（当前 DB 版本）
输出: data/prompts/planner.v3.txt, data/prompts/worker.v4.txt
"""
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
SRC = ROOT / "data" / "prompts" / "source"
OUT = ROOT / "data" / "prompts"

OLD_PLANNER_A = """  a. **版本优先**：若最近事实里有 `tech:` 记录（形如 `tech: php 8.3.12 (X-Powered-By)`），而该产品尚无验证结论（既无 finding，也无 `rejected: CVE-…` 事实）→ 本轮**优先派定向验证意图**，并暂停一切"发现类"意图（目录爆破、端点枚举、参数 fuzz）。这类意图的 summary 必须写明：产品、版本、候选 CVE 编号、要执行的验证动作；派单时把该 CVE 的 `check_hint` 摘要抄进 summary，worker 才知道怎么验。"""

NEW_PLANNER_A = """  a. **版本定向（有上限的快车道，不独占预算）**：仅当三条同时成立才追加定向验证意图——①已有 `tech:` 事实（形如 `tech: php 8.3.12 (X-Powered-By)`）②该产品尚无验证结论（既无 finding，也无 `rejected: CVE-…` 事实）③vulndb 对该版本有候选。**同时最多 2 条**，且**不得**因它停派数据面（b）与发现面意图；没有版本线索时本条不适用，直接走 b。
     - summary 必须写明产品、版本、候选 CVE 编号与验证动作，并把该 CVE 的 `check_hint` 摘要抄进去。
     - **退出阀**：同一产品连续 2 次未能定出版本 → 记一条 `version_undeterminable` 事实，20 轮内不再为它派指纹意图。
     - **结案阀**：候选全部 `rejected` → 该产品结案，不再查。
     - **拿不到版本不构成"不能攻击"**：直接回到数据面与发现面，别在指纹上空转。"""

OLD_WORKER_HEAD = """**定向优先（本意图先做这个，再考虑盲探）**："""

NEW_WORKER_HEAD = """**定向优先（仅当本意图与版本/CVE 相关时适用；越权、上传、逻辑类意图直接执行本意图，跳过本节）**：

若本意图没有点名版本或 CVE，不要在指纹上花超过 2 次请求；拿不到就走本意图本身的手法，不要为"先把版本搞清楚"而偏离任务。"""


def patch(name: str, old: str, new: str, src: pathlib.Path, dst: pathlib.Path) -> bool:
    text = src.read_text(encoding="utf-8")
    if new.split("\n")[0] in text:
        print(f"  SKIP  {name}: 已是最新版")
        dst.write_text(text, encoding="utf-8")
        return True
    n = text.count(old)
    if n != 1:
        print(f"  FAIL  {name}: 锚点命中 {n} 次（应为 1）")
        return False
    dst.write_text(text.replace(old, new), encoding="utf-8")
    print(f"  OK    {name}: 替换 1 处，{len(text)} -> {len(dst.read_text(encoding='utf-8'))} chars -> {dst.name}")
    return True


def main() -> int:
    ok = True
    ok &= patch("planner 4.0-a", OLD_PLANNER_A, NEW_PLANNER_A,
                SRC / "planner.txt", OUT / "planner.v3.txt")
    ok &= patch("worker 定向段", OLD_WORKER_HEAD, NEW_WORKER_HEAD,
                SRC / "worker.txt", OUT / "worker.v4.txt")
    print("\n结果:", "已生成" if ok else "有失败")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
