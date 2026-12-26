#!/usr/bin/env python3
"""agent_slots.py — 改81 真实兵力计数器（唯一并发口径）。

背景：processing/ 占位文件只涨不跌（agent 崩了没人收、claim 了没 spawn 永远占着），
拿它当并发账本会把槽位永远锁死（2026-10-03 grz 实测：191 占位 vs 31 真兵）。
真实在跑的 subagent 数只能数会话自己的 subagents 目录（FleetView 同源数据）：
  {project_dir}/{session_id}/subagents/agent-*.meta.json  → agentType
  对应 agent-*.jsonl mtime → 是否还活着（每个 API turn 都会写）

用法：
  agent_slots.py <sdir>                    # 打印全部分类计数（key=value 一行）
  agent_slots.py <sdir> scout              # 只打印活跃 scout 数（整数）
  agent_slots.py <sdir> attacker           # 只打印活跃 attacker 数（整数）
  agent_slots.py <sdir> free <kind> <N>    # 打印空槽 max(0, N - 活跃数)
  agent_slots.py <sdir> orphans            # 打印孤儿占位文件路径（每行一个，供 P0 回收）

孤儿判定（三条全满足）：
  ① 占位文件年龄 ≥ 900s
  ② 没有任何活跃 agent 的 TASK_FILE 指向它，且没有活的 headless worker pid 指向它
  ③ spawn_requests/{pending,processing} 里没有等待 spawn 的请求指向它
"""
import glob
import json
import os
import re
import sys
import time

IDLE = int(os.environ.get("XJ_AGENT_IDLE", "600"))      # jsonl 静默超此秒数 = 已死
ORPHAN_AGE = int(os.environ.get("XJ_ORPHAN_AGE", "900"))  # 占位最小年龄才算孤儿
RESERVED_SPAWN_MAX_AGE = int(os.environ.get("XJ_RESERVED_SPAWN_AGE", "1800"))  # 改86: 超此年龄的 spawn 不算 reserved
KNOWN_TYPES = ("scout", "attacker", "dispatcher", "slot-filler", "watchdog")


def _slug(sdir):
    return re.sub(r"[^A-Za-z0-9]", "-", os.path.abspath(sdir).rstrip("/"))


def find_subagents_dir(sdir):
    """定位当前会话的 subagents/ 目录：优先 .session_id 钉住的，否则取最新活动的。"""
    # 1) sdir 内钉住的 session id（如 hook 写入）
    try:
        sid = open(f"{os.path.abspath(sdir.rstrip('/'))}/pipeline/.session_id").read().strip()
        p = f"/root/.claude/projects/{_slug(sdir)}/{sid}/subagents"
        if os.path.isdir(p):
            return p
    except Exception:
        pass
    # 2) 项目 slug 下最新的 subagents 目录
    cands = glob.glob(f"/root/.claude/projects/{_slug(sdir)}/*/subagents")
    if not cands:  # 3) 兜底：全项目扫（仅在 slug 推导失败时）
        cands = glob.glob("/root/.claude/projects/*/*/subagents")
    best, best_t = None, 0.0
    for c in cands:
        t = 0.0
        for f in glob.glob(os.path.join(c, "agent-*.jsonl")):
            t = max(t, os.path.getmtime(f))
        if t > best_t:
            best, best_t = c, t
    return best


def active_agents(sdir):
    """返回 {agent_id: (agentType, jsonl_path)}，只含活跃的。"""
    sdir_out = find_subagents_dir(sdir)
    if not sdir_out:
        return {}
    now = time.time()
    out = {}
    for mf in glob.glob(os.path.join(sdir_out, "agent-*.meta.json")):
        try:
            meta = json.load(open(mf))
        except Exception:
            continue
        jl = mf[:-len(".meta.json")] + ".jsonl"
        if not os.path.exists(jl):
            continue
        if now - os.path.getmtime(jl) > IDLE:
            continue
        aid = os.path.basename(mf)[len("agent-"):-len(".meta.json")]
        t = meta.get("agentType", "?")
        ct = meta.get("customAgentType")
        if ct in KNOWN_TYPES:
            t = ct          # 具名 agent（atk-* 等）按 customAgentType 归类，防空账
        elif t.startswith("atk-"):
            t = "attacker"
        out[aid] = (t, jl)
    return out


def _active_task_files(sdir, act):
    """活跃 agent 首条 prompt 里的 TASK_FILE 集合（占位互斥判定用）。"""
    tfs = set()
    for _, jl in act.values():
        try:
            with open(jl) as fh:
                for line in fh:
                    try:
                        d = json.loads(line)
                    except Exception:
                        continue
                    if d.get("type") != "user":
                        continue
                    m = d.get("message") or {}
                    c = m.get("content")
                    if isinstance(c, list):
                        t = " ".join(x.get("text", "") for x in c
                                     if isinstance(x, dict) and x.get("type") == "text")
                    else:
                        t = str(c)
                    hit = re.search(r"TASK_FILE:\s*(\S+)", t)
                    if hit:
                        tfs.add(os.path.abspath(hit.group(1)))
                    break
        except Exception:
            continue
    return tfs


def _live_worker_tasks(sdir):
    """活的 headless worker pidfile 引用的任务路径（legacy 模式占位不误杀）。"""
    live = set()
    for pf in glob.glob(f"{sdir}/worker_pids/*.json"):
        try:
            d = json.load(open(pf))
        except Exception:
            continue
        pid = d.get("pid")
        task = d.get("task", "")
        if not pid or not task:
            continue
        try:
            os.kill(int(pid), 0)
            live.add(os.path.abspath(f"{sdir}/pipeline/chase_queue/processing/{os.path.basename(task)}"
                                     if not task.startswith("/") else task))
            live.add(task)  # task 可能无 .queue.json 后缀，两种形态都留
        except Exception:
            continue
    return live


def _reserved_requests(sdir):
    """spawn_requests pending+processing 引用的 task_file（还在等 spawn 或 spawn 中）。"""
    refs = set()
    for stage in ("pending", "processing"):
        for f in glob.glob(f"{sdir}/pipeline/spawn_requests/{stage}/*.spawn.json"):
            try:
                tf = json.load(open(f)).get("task_file", "")
            except Exception:
                continue
            if tf:
                # 改86：spawn 年龄超过阈值不再算 reserved——防止陈旧 spawn 把
                # 孤儿 queue 占位永久锁在 processing（watchdog r4 双层自锁根因）
                if time.time() - os.path.getmtime(f) < RESERVED_SPAWN_MAX_AGE:
                    refs.add(os.path.abspath(tf))
    return refs


def orphan_placeholders(sdir):
    now = time.time()
    act = active_agents(sdir)
    used = _active_task_files(sdir, act) | _live_worker_tasks(sdir) | _reserved_requests(sdir)
    out = []
    for q in ("scout_queue", "chase_queue"):
        for f in glob.glob(f"{sdir}/pipeline/{q}/processing/*.queue.json"):
            if now - os.path.getmtime(f) < ORPHAN_AGE:
                continue
            if os.path.abspath(f) in used:
                continue
            out.append(f)
    return sorted(out)


def counts(sdir):
    c = {k: 0 for k in KNOWN_TYPES}
    c["other"] = 0
    for _, (t, _) in active_agents(sdir).items():
        c[t if t in c else "other"] += 1
    c["total"] = sum(v for k, v in c.items() if k != "total")
    return c


def active_exempt(sdir):
    """活跃 attacker 中 P0_/CRITICAL 豁免兵数量（不占 30 常规额度，AUTHORIZATION critical_bypass 口径）。
    改87：原 atk-* 具名判据在本项目为 0（兵全叫 attacker），改为按 TASK_FILE 严重度分类——
    P0_ 队列文件 或 queue severity∈{critical,CRITICAL} → 豁免。watchdog r6 裁定执行化。"""
    act = active_agents(sdir)
    now = time.time()
    n = 0
    for _aid, (typ, jl) in act.items():
        if typ != "attacker":
            continue
        t = typ
        try:
            if now - os.path.getmtime(jl) > IDLE:
                continue
        except OSError:
            continue
        tf = ""
        try:
            with open(jl) as fh:
                for line in fh:
                    try:
                        d = json.loads(line)
                    except Exception:
                        continue
                    if d.get("type") != "user":
                        continue
                    m = d.get("message") or {}
                    c = m.get("content")
                    if isinstance(c, list):
                        txt = " ".join(x.get("text", "") for x in c
                                       if isinstance(x, dict) and x.get("type") == "text")
                    else:
                        txt = str(c)
                    hit = re.search(r"TASK_FILE:\s*(\S+)", txt)
                    if hit:
                        tf = hit.group(1)
                    break
        except Exception:
            continue
        base = os.path.basename(tf)
        if not base:
            continue
        if base.startswith("P0_"):
            n += 1
            continue
        for stage in ("processing", "pending", "done"):
            q = os.path.join(sdir, "pipeline", "chase_queue", stage, base)
            if os.path.exists(q):
                try:
                    sev = str(json.load(open(q)).get("severity", "")).lower()
                    if sev in ("critical",):
                        n += 1
                except Exception:
                    pass
                break
        else:
            # 改90（watchdog r11）：queue 已归档出三目录 → 回退查 spawn json 的 severity
            # （dispatcher 写 spawn 时已带 severity 字段，不再受 queue 生命周期影响）
            for stage in ("processing", "done"):
                for sf in glob.glob(os.path.join(sdir, "pipeline", "spawn_requests", stage, "*.spawn.json")):
                    try:
                        sj = json.load(open(sf))
                    except Exception:
                        continue
                    if os.path.basename(str(sj.get("task_file") or "")) != base:
                        continue
                    if str(sj.get("severity", "")).lower() == "critical":
                        n += 1
                        break
                else:
                    continue
                break
    return n


def main(argv):
    if len(argv) < 1:
        print(__doc__.strip())
        return 2
    sdir = argv[0]
    rest = argv[1:]

    if not rest:
        c = counts(sdir)
        print(" ".join(f"{k}={c[k]}" for k in list(KNOWN_TYPES) + ["other", "total"]))
        return 0

    kind = rest[0]
    if kind in KNOWN_TYPES or kind == "other":
        print(counts(sdir)[kind])
        return 0

    if kind == "atk_exempt":
        print(active_exempt(sdir))
        return 0

    if kind == "free" and len(rest) >= 3:
        limit = int(rest[2])
        active = counts(sdir).get(rest[1], 0)
        print(max(0, limit - active))
        return 0

    if kind == "orphans":
        for f in orphan_placeholders(sdir):
            print(f)
        return 0

    print(f"未知模式: {kind}", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
