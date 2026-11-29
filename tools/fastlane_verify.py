#!/usr/bin/env python3
"""FAST（快车道）落地验收：一条命令看清"现在到底生效了什么"。

在另一个窗口持续改代码的情况下，每轮构建/重启后跑一遍，避免"以为生效了"。

用法:
  python tools/fastlane_verify.py
  python tools/fastlane_verify.py --base http://127.0.0.1:8787 --key <path>

退出码: 0 = 核心项全绿；1 = 有 FAIL
"""
import argparse
import json
import pathlib
import subprocess
import sys
import tempfile

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from apply_a3 import call, sign_jwt  # noqa: E402

ROOT = pathlib.Path(__file__).resolve().parent.parent
PG = "artex-postgres-1"
APP = "artex-artex-1"

PLANNER_REQUIRED = {
    "FAST 车道语义": "版本定向（有上限的快车道",
    "退出阀": "version_undeterminable",
    "预算上限": "同时最多 2 条",
    "否证不重派": "否证不重派",
}
PLANNER_FORBIDDEN = {"旧的独占式表述": '暂停一切"发现类"意图'}

WORKER_REQUIRED = {
    "作用域收窄": "仅当本意图与版本/CVE 相关时适用",
    "指纹次数上限": "不要在指纹上花超过 2 次请求",
    "候选验证": "lookup_vuln",
}

SKILLS_EXPECTED = {"runtime-fingerprint", "vulndb-query",
                   "php-runtime-exploit", "data-sink-hunt"}


def sh(cmd: str) -> str:
    try:
        out = subprocess.run(cmd, shell=True, capture_output=True, text=True,
                             encoding="utf-8", errors="replace", timeout=60)
        return (out.stdout or "").strip()
    except Exception as exc:  # noqa: BLE001
        return f"<err {exc}>"


def psql(sql: str) -> str:
    """SQL 走 stdin（-f -），避免单引号穿过 sh -c 时被截断。"""
    cmd = ["docker", "exec", "-i", PG, "sh", "-c",
           'psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB" -At -f -']
    try:
        out = subprocess.run(cmd, input=sql, capture_output=True, text=True,
                             encoding="utf-8", errors="replace", timeout=60)
        return (out.stdout or "").strip()
    except Exception as exc:  # noqa: BLE001
        return f"<err {exc}>"


def fetch_key():
    dst = pathlib.Path(tempfile.gettempdir()) / "artex_fastlane.key"
    r = subprocess.run(f"docker cp {APP}:/app/jwt.key {dst}", shell=True,
                       capture_output=True)
    return dst if r.returncode == 0 and dst.exists() else None


def main() -> int:
    try:
        sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    except Exception:  # noqa: BLE001
        pass

    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:8787")
    ap.add_argument("--key", default="")
    args = ap.parse_args()

    key_path = pathlib.Path(args.key) if args.key else fetch_key()
    token = sign_jwt(key_path.read_bytes().strip()) if key_path else ""

    rows = []

    def add(name, ok, detail=""):
        rows.append(("OK  " if ok else "FAIL", name, detail))

    def warn(name, detail):
        rows.append(("WARN", name, detail))

    # 1. 运行实例
    started = sh(f"docker inspect -f '{{{{.State.StartedAt}}}}' {APP}")
    bin_ts = sh(f"docker exec {APP} stat -c %y /app/artex")
    add("实例在跑", bool(started), f"启动 {started[:19]} | 二进制 {bin_ts[:19]}")

    # 2. 工具可见性 + 编译期符号（surface 是 graph_overview 的字段，不一定是独立工具）
    st, body = call(f"{args.base}/api/tools", token) if token else (0, "")
    add("lookup_vuln 工具", "lookup_vuln" in body, f"HTTP {st}")
    # 容器里没有 strings 命令（busybox），用 grep -a 直接扫二进制
    def sym_hits(key: str) -> int:
        out = sh(f"docker exec {APP} sh -c \"grep -a -c '{key}' /app/artex || true\"")
        return int(out) if out.isdigit() else 0

    hits = {k: sym_hits(k) for k in ("gaps_top", "tech_matrix", "untested")}
    add("surface 已编译进二进制", hits["gaps_top"] > 0,
        f"gaps_top={hits['gaps_top']} tech_matrix={hits['tech_matrix']} untested={hits['untested']}")

    # 3. 提示词语义
    planner = psql("SELECT length(template_text)||'|'||template_text FROM agents a JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.key='planner'")
    worker = psql("SELECT length(template_text)||'|'||template_text FROM agents a JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.key='worker'")
    pver = psql("SELECT p.version FROM agents a JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.key='planner'")
    wver = psql("SELECT p.version FROM agents a JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.key='worker'")
    pchars = planner.split("|")[0] if "|" in planner else "0"
    wchars = worker.split("|")[0] if "|" in worker else "0"
    add("planner 提示词存在", len(planner) > 1000, f"v{pver} {pchars} 字")
    add("worker 提示词存在", len(worker) > 500, f"v{wver} {wchars} 字")
    for label, needle in PLANNER_REQUIRED.items():
        add(f"planner·{label}", needle in planner)
    for label, needle in PLANNER_FORBIDDEN.items():
        add(f"planner·未回退({label})", needle not in planner, "出现即被旧版覆盖")
    for label, needle in WORKER_REQUIRED.items():
        add(f"worker·{label}", needle in worker)

    # 4. 技能可见性
    st, out = call(f"{args.base}/api/agents/worker/visibility", token) if token else (0, "")
    try:
        vis = set(json.loads(out).get("skill") or [])
    except Exception:  # noqa: BLE001
        vis = set()
    missing = SKILLS_EXPECTED - vis
    add("worker 技能可见性", not missing,
        f"缺 {sorted(missing)}" if missing else f"{len(vis)} 个")

    # 5. 数据与表
    table = psql("SELECT to_regclass('exploration_progress_intent') IS NOT NULL")
    warn("schema 新表 exploration_progress_intent",
         "已建" if table.lower() in ("t", "true") else "未建（未提交改动没进构建）")
    vdb = ROOT / "internal" / "vulndb" / "data" / "php.json"
    add("vulndb 已进仓库(internal/)", vdb.exists(),
        str(vdb.relative_to(ROOT)) if vdb.exists() else "缺")

    # 6. 工作区状态
    dirty = [l for l in sh("git status --porcelain").splitlines() if l.strip()]
    head = sh("git log --oneline -1")
    warn("工作区改动", f"{len(dirty)} 个文件未提交 | HEAD {head[:60]}")

    print("\nFAST 落地状态")
    print("=" * 78)
    for icon, name, detail in rows:
        print(f"[{icon}] {name:<34} {detail}")
    print("=" * 78)
    n_ok = len([r for r in rows if r[0] == "OK  "])
    n_bad = len([r for r in rows if r[0] == "FAIL"])
    n_warn = len([r for r in rows if r[0] == "WARN"])
    print(f"通过 {n_ok} | 失败 {n_bad} | 提示 {n_warn}")
    return 0 if n_bad == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
