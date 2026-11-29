#!/usr/bin/env python3
"""通过 HTTP API 应用 A3 提示词补丁（planner / worker）。

用法:
  python tools/apply_a3.py --key /tmp/jwt.key --base http://127.0.0.1

行为:
  1. 用实例的 jwt.key 签一个 HS256 token（与 server/auth.go signJWT 一致：sub=ARTEX）
  2. PUT /api/agents/{key}/prompt 提交全文（服务端自动建新版本）
  3. GET  /api/agents/{key}/prompts 确认版本号 +1
  4. POST /api/agents/{key}/prompt/preview 验证模板渲染无报错

不落盘任何密钥；token 只在内存里。
"""
import argparse
import base64
import hashlib
import hmac
import json
import pathlib
import sys
import time
import urllib.error
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parent.parent
PROMPTS = ROOT / "data" / "prompts"


def b64u(raw: bytes) -> str:
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode()


def sign_jwt(key: bytes, ttl: int = 3600) -> str:
    now = int(time.time())
    header = {"alg": "HS256", "typ": "JWT"}
    claims = {"sub": "ARTEX", "exp": now + ttl, "iat": now}
    signing = f"{b64u(json.dumps(header, separators=(',', ':')).encode())}." \
              f"{b64u(json.dumps(claims, separators=(',', ':')).encode())}"
    sig = hmac.new(key, signing.encode(), hashlib.sha256).digest()
    return f"{signing}.{b64u(sig)}"


def call(url: str, token: str, method: str = "GET", body: dict | None = None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(url, data=data, method=method)
    req.add_header("Authorization", f"Bearer {token}")
    req.add_header("Cookie", f"artex_token={token}")
    if data is not None:
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, r.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")
    except Exception as e:  # noqa: BLE001
        return 0, f"{type(e).__name__}: {e}"


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--key", required=True, help="jwt.key 路径")
    ap.add_argument("--base", default="http://127.0.0.1", help="ARTex 地址")
    ap.add_argument("--agents", default="planner,worker")
    args = ap.parse_args()

    key = pathlib.Path(args.key).read_bytes().strip()
    if len(key) < 32:
        print(f"密钥长度异常: {len(key)}")
        return 1
    token = sign_jwt(key)
    base = args.base.rstrip("/")
    failed = 0

    for agent in [a.strip() for a in args.agents.split(",") if a.strip()]:
        src = PROMPTS / f"{agent}.A3.txt"
        if not src.exists():
            print(f"  SKIP  {agent}: 缺少 {src}")
            failed += 1
            continue
        body = src.read_text(encoding="utf-8")

        # 保存前的版本，用于对比
        st, out = call(f"{base}/api/agents/{agent}/prompts", token)
        before = None
        try:
            vers = json.loads(out)
            if isinstance(vers, dict):
                vers = vers.get("versions", [])
            before = max((v.get("version", 0) for v in vers), default=0)
        except Exception:  # noqa: BLE001
            pass

        st, out = call(f"{base}/api/agents/{agent}/prompt", token,
                       "PUT", {"template": body, "note": "A3 调度顺序补丁（版本优先/数据面优先/否证不重派）"})
        if st not in (200, 201):
            print(f"  FAIL  {agent} 保存失败 HTTP {st}: {out[:300]}")
            failed += 1
            continue

        st2, out2 = call(f"{base}/api/agents/{agent}/prompts", token)
        after = None
        try:
            vers = json.loads(out2)
            if isinstance(vers, dict):
                vers = vers.get("versions", [])
            after = max((v.get("version", 0) for v in vers), default=0)
        except Exception:  # noqa: BLE001
            pass

        st3, out3 = call(f"{base}/api/agents/{agent}/prompt/preview", token, "POST", {})
        preview_ok = st3 == 200
        mark = "OK  " if (after and (before is None or after > before) and preview_ok) else "WARN"
        print(f"  {mark}  {agent:<8} 版本 {before} -> {after}  预览 HTTP {st3}  字数 {len(body)}")
        if not preview_ok:
            print(f"        ! 预览失败: {out3[:300]}")
            failed += 1

    print("\n结果:", "应用成功" if not failed else f"{failed} 项有问题")
    return 0 if not failed else 1


if __name__ == "__main__":
    sys.exit(main())
