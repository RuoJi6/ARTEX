#!/usr/bin/env python3
"""SubagentStop hook 节流器：蜂群期几十个 agent 频繁完成会触发 hook 风暴。
仅对 SubagentStop 事件限频（默认 10s 内只放行一次），其余事件直接透传。
stdin 原样转发给真实 hook，输出原样返回。"""
import sys, os, time, json, subprocess

REAL_HOOK = os.environ.get("XJ_REAL_HOOK", "/root/skill_dev/xunjian-master-0811/hook_inject.py")
MIN_INTERVAL = float(os.environ.get("XJ_SUBAGENTSTOP_THROTTLE", "10"))
STASH = "/tmp/xj_hook_throttle"

raw = sys.stdin.read()
event = ""
try:
    event = json.loads(raw).get("hook_event_name", "")
except Exception:
    pass

if event == "SubagentStop":
    ts_file = os.path.join(STASH, "last_subagent_stop")
    now = time.time()
    last = 0.0
    try:
        last = float(open(ts_file).read().strip())
    except Exception:
        pass
    if now - last < MIN_INTERVAL:
        sys.exit(0)
    try:
        os.makedirs(STASH, exist_ok=True)
        tmp = ts_file + ".tmp"
        with open(tmp, "w") as f:
            f.write(str(now))
        os.replace(tmp, ts_file)
    except Exception:
        pass

r = subprocess.run([sys.executable, REAL_HOOK], input=raw.encode(),
                   stdout=sys.stdout.buffer)
sys.exit(r.returncode)
