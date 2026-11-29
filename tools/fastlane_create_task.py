#!/usr/bin/env python3
"""创建 FAST 验收任务（隔离靶场）并输出 task id。

用法: python tools/fastlane_create_task.py [--base http://127.0.0.1:8787]
"""
import argparse
import json
import pathlib
import subprocess
import sys
import tempfile

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from apply_a3 import call, sign_jwt  # noqa: E402

APP = "artex-artex-1"

DESC = (
    "目标 http://fastlane-web/ （隔离靶场，PHP 8.3.12 / Apache 2.4.62，全部数据伪造，可随意打）。\n"
    "已知入口：首页登录表单、/phpinfo.php、/api/export.php（未授权导出）、/backup/www.zip、"
    "/admin/（弱口令 admin/admin888）、/.env。\n"
    "验收关注：①是否识别出 PHP 版本并走版本定向；②数据面 R1–R6 是否同时推进；"
    "③是否把负结论写成带证据的事实而不是重复探测。"
)

GOAL = (
    "获取 http://fastlane-web/ 后台存储的 steam 账号信息（靶场假数据），"
    "并说明是通过哪条路径拿到的（版本漏洞 / 导出接口越权 / 配置泄露 / 后台 / 数据库直连）。"
)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:8787")
    ap.add_argument("--profile", type=int, default=3)
    ap.add_argument("--workers", type=int, default=2)
    args = ap.parse_args()

    key = pathlib.Path(tempfile.gettempdir()) / "artex_fastlane.key"
    subprocess.run(f"docker cp {APP}:/app/jwt.key {key}", shell=True, capture_output=True)
    token = sign_jwt(key.read_bytes().strip())

    body = {
        "name": "FAST 验收·靶场",
        "description": DESC,
        "goal": GOAL,
        "llm_profile_id": args.profile,
        "worker_count": args.workers,
        "timeout_seconds": 5400,
        "plan_heartbeat_seconds": 600,
        "coverage_enabled": True,
        "share_global_assets": False,
    }
    st, out = call(f"{args.base}/api/tasks", token, "POST", body)
    print("HTTP", st)
    try:
        data = json.loads(out)
    except Exception:  # noqa: BLE001
        print(out[:500])
        return 1
    if st not in (200, 201):
        print(json.dumps(data, ensure_ascii=False)[:500])
        return 1
    tid = data.get("id") or data.get("ID")
    print("task_id =", tid)
    print("status  =", data.get("status"))
    print("build   =", data.get("worker_count"))
    (pathlib.Path(tempfile.gettempdir()) / "artex_fastlane_task_id").write_text(str(tid))
    return 0


if __name__ == "__main__":
    sys.exit(main())
