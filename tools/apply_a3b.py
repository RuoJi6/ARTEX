#!/usr/bin/env python3
"""应用 A3b 修正补丁（planner v3 / worker v4），并做两次落库校验。

planner 的库内记录在 22:23 前后发现已被清空（agent 2 的 agent_prompts 行数为 0），
所以这里直接用本地快照 data/prompts/planner.A3.txt 作为基线重建。
"""
import pathlib
import sys
import time

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from apply_a3 import call, sign_jwt  # noqa: E402

ROOT = pathlib.Path(__file__).resolve().parent.parent
PROMPTS = ROOT / "data" / "prompts"

OLD_PLANNER_A = """  a. **版本优先**：若最近事实里有 `tech:` 记录（形如 `tech: php 8.3.12 (X-Powered-By)`），而该产品尚无验证结论（既无 finding，也无 `rejected: CVE-…` 事实）→ 本轮**优先派定向验证意图**，并暂停一切"发现类"意图（目录爆破、端点枚举、参数 fuzz）。这类意图的 summary 必须写明：产品、版本、候选 CVE 编号、要执行的验证动作；派单时把该 CVE 的 `check_hint` 摘要抄进 summary，worker 才知道怎么验。"""

NEW_PLANNER_A = """  a. **版本定向（有上限的快车道，不独占预算）**：仅当三条同时成立才追加定向验证意图——①已有 `tech:` 事实（形如 `tech: php 8.3.12 (X-Powered-By)`）②该产品尚无验证结论（既无 finding，也无 `rejected: CVE-…` 事实）③vulndb 对该版本有候选。**同时最多 2 条**，且**不得**因它停派数据面（b）与发现面意图；没有版本线索时本条不适用，直接走 b。
     - summary 必须写明产品、版本、候选 CVE 编号与验证动作，并把该 CVE 的 `check_hint` 摘要抄进去。
     - **退出阀**：同一产品连续 2 次未能定出版本 → 记一条 `version_undeterminable` 事实，20 轮内不再为它派指纹意图。
     - **结案阀**：候选全部 `rejected` → 该产品结案，不再查。
     - **拿不到版本不构成"不能攻击"**：直接回到数据面与发现面，别在指纹上空转。"""


def main() -> int:
    key = pathlib.Path(sys.argv[1]).read_bytes().strip()
    base = sys.argv[2].rstrip("/") if len(sys.argv) > 2 else "http://127.0.0.1:8787"
    token = sign_jwt(key)

    # planner：本地快照 + 修正
    p_src = (PROMPTS / "planner.A3.txt").read_text(encoding="utf-8")
    if NEW_PLANNER_A.split("\n")[0] in p_src:
        p_body, how = p_src, "已是修正版"
    else:
        if p_src.count(OLD_PLANNER_A) != 1:
            print(f"  FAIL  planner: 锚点命中 {p_src.count(OLD_PLANNER_A)} 次")
            return 1
        p_body, how = p_src.replace(OLD_PLANNER_A, NEW_PLANNER_A), "已替换 4.0-a"

    w_body = (PROMPTS / "worker.v4.txt").read_text(encoding="utf-8")

    tasks = [("planner", p_body, how), ("worker", w_body, "A3b 作用域修正")]
    failed = 0
    for agent, body, how in tasks:
        st, out = call(f"{base}/api/agents/{agent}/prompt", token, "PUT",
                       {"template": body, "note": f"A3b {how}：版本定向改为有配额+退出阀"})
        if st not in (200, 201):
            print(f"  FAIL  {agent}: HTTP {st} {out[:200]}")
            failed += 1
            continue
        print(f"  OK    {agent}: 已写入 {len(body)} chars ({how})")

    # 两次校验：立即 + 8 秒后，确认不是被什么东西又清掉
    for delay in (0, 8):
        if delay:
            time.sleep(delay)
        print(f"\n--- 落库校验（+{delay}s）---")
        for agent in ("planner", "worker"):
            st, out = call(f"{base}/api/agents/{agent}/prompts", token)
            vers = []
            try:
                data = __import__("json").loads(out)
                vers = data.get("versions", data) if isinstance(data, dict) else data
            except Exception:  # noqa: BLE001
                pass
            nums = [v.get("version") for v in vers] if isinstance(vers, list) else []
            print(f"  {agent:<8} HTTP {st}  版本 {sorted(nums) if nums else '（空！）'}")
            if not nums:
                failed += 1

    # 预览渲染
    for agent in ("planner", "worker"):
        st, _ = call(f"{base}/api/agents/{agent}/prompt/preview", token, "POST", {})
        print(f"  {agent:<8} preview HTTP {st}")
        if st != 200:
            failed += 1

    print("\n结果:", "应用成功" if not failed else f"{failed} 项有问题")
    return 0 if not failed else 1


if __name__ == "__main__":
    sys.exit(main())
