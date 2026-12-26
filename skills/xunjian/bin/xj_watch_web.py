#!/usr/bin/env python3
"""xj_watch_web — XJ Watch 实时监控 Web 面板
Usage: xj_watch_web [--port PORT] [--bind HOST]
Config: /opt/systems/xj-watch-web/config.json
"""

import ctypes, fcntl, hashlib, hmac, json, mimetypes, os, queue, re, secrets
import select, socket, struct, sys, threading, time
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlparse

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import agent_slots  # 改81 真实兵力口径 —— 与 queue_daemon SLOT-FREE 同源

# ── 配置 ──────────────────────────────────────────────────────────────────────
CONFIG_PATH  = Path("/opt/systems/xj-watch-web/config.json")
DIST         = Path("/opt/systems/xj-watch-web/frontend/dist")  # 新版 TDesign SPA 构建产物
DEFAULT_PORT = 8899
DEFAULT_BIND = "127.0.0.1"
SESSION_TTL  = 86400 * 7   # 7 天
SCAN_ROOTS   = ["/root/work", "/root/deep", "/root/research", "/root/xj"]
DEBOUNCE     = 0.3
HEARTBEAT    = 12.0

# ── 全局状态 ──────────────────────────────────────────────────────────────────
_sessions: dict[str, dict] = {}
_sessions_lock = threading.Lock()
_active_sdir: Path | None = None
_sdir_lock = threading.Lock()

# ── Config ────────────────────────────────────────────────────────────────────
def load_cfg() -> dict:
    try:
        return json.loads(CONFIG_PATH.read_text())
    except Exception:
        return {}

def save_cfg(cfg: dict):
    # 防陈旧覆盖（2026-09-05 yb16 事故根因）：双实例并存时，旧实例内存里无凭据的 cfg
    # 被 save_cfg 写盘 → username/password_hash 丢失 → 后续重启全走"首次运行"交互分支崩溃。
    # 内存 cfg 缺凭据时从磁盘读回，凭据只允许显式改密路径覆盖。
    if not cfg.get("username"):
        try:
            disk = json.loads(CONFIG_PATH.read_text())
            if disk.get("username"):
                cfg["username"] = disk["username"]
                cfg["password_hash"] = disk.get("password_hash", "")
        except Exception:
            pass
    CONFIG_PATH.parent.mkdir(parents=True, exist_ok=True)
    CONFIG_PATH.write_text(json.dumps(cfg, indent=2, ensure_ascii=False))

# ── Auth ──────────────────────────────────────────────────────────────────────
def hash_pw(pw: str) -> str:
    salt = secrets.token_hex(16)
    h = hashlib.pbkdf2_hmac("sha256", pw.encode(), salt.encode(), 200_000)
    return f"pbkdf2:{salt}:{h.hex()}"

def verify_pw(pw: str, stored: str) -> bool:
    try:
        _, salt, hx = stored.split(":", 2)
        h = hashlib.pbkdf2_hmac("sha256", pw.encode(), salt.encode(), 200_000)
        return hmac.compare_digest(h.hex(), hx)
    except Exception:
        return False

def new_session(username: str) -> str:
    token = secrets.token_urlsafe(40)
    with _sessions_lock:
        _sessions[token] = {"user": username, "ts": time.time()}
    return token

def get_session(req_handler) -> dict | None:
    cookie = req_handler.headers.get("Cookie", "")
    token = None
    for part in cookie.split(";"):
        k, _, v = part.strip().partition("=")
        if k.strip() == "xjw":
            token = v.strip()
    if not token:
        return None
    with _sessions_lock:
        s = _sessions.get(token)
        if s and (time.time() - s["ts"]) < SESSION_TTL:
            return s
    return None

# ── 数据收集 ──────────────────────────────────────────────────────────────────
def _lj(path: Path):
    try:
        return json.loads(path.read_text(errors="replace"))
    except Exception:
        return None

def _age(path: Path) -> float | None:
    try:
        return time.time() - path.stat().st_mtime
    except Exception:
        return None

def _pts(val) -> float:
    if isinstance(val, (int, float)):
        return float(val)
    try:
        return datetime.fromisoformat(str(val).replace("Z", "+00:00")).timestamp()
    except Exception:
        return 0.0

def _own_slot_counts(sdir) -> dict:
    """slug 守卫失败时的兜底：按每个活兵首条 prompt 的 TASK_FILE 归属本项目计数。
    （herofincorp 实测 2026-10-05：会话从 /root/work 启动 → subagents 目录挂在
    projects/-root-work/<sid>/ 下，_slug(sdir) 匹配不上被误判成 0 兵）"""
    pat = re.compile(r"TASK_FILE:\s*(\S+)")
    sdir_abs = os.path.abspath(str(sdir)).rstrip("/")
    slot: dict = {}
    for _aid, (typ, jl) in agent_slots.active_agents(str(sdir)).items():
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
                    hit = pat.search(t)
                    if hit and os.path.abspath(hit.group(1)).startswith(sdir_abs + os.sep):
                        slot[typ] = slot.get(typ, 0) + 1
                    break
        except Exception:
            continue
    return slot


def _live_agent_brief(sdir, tf_abs) -> dict | None:
    """活兵实际收到的完整任务说明：按 TASK_FILE（含 spawn.json→task_file 映射）反查活跃 subagent，
    返回其 jsonl 首条 user 消息全文 + 代理元信息。占位文件本身通常没有 prompt 字段。"""
    try:
        act = agent_slots.active_agents(str(sdir))
    except Exception:
        return None
    if not act:
        return None
    tf_abs = os.path.abspath(str(tf_abs))
    sr_base = Path(sdir) / "pipeline" / "spawn_requests"
    now = time.time()
    for aid, (typ, jl) in act.items():
        try:
            hit_path = None
            first = None
            with open(jl) as fh:
                for line in fh:
                    try:
                        d = json.loads(line)
                    except Exception:
                        continue
                    if d.get("type") != "user":
                        continue
                    c = (d.get("message") or {}).get("content")
                    if isinstance(c, list):
                        t = " ".join(x.get("text", "") for x in c
                                     if isinstance(x, dict) and x.get("type") == "text")
                    else:
                        t = str(c)
                    m = re.search(r"TASK_FILE:\s*(\S+)", t)
                    first = t
                    hit_path = m.group(1) if m else ""
                    break
            if not first:
                continue
            match = os.path.abspath(hit_path) == tf_abs
            if not match and "spawn_requests" in hit_path:
                nm = os.path.basename(hit_path)
                for stage in ("pending", "processing", "done"):
                    try:
                        stf = json.loads((sr_base / stage / nm).read_text()).get("task_file", "")
                    except Exception:
                        continue
                    if stf and os.path.abspath(stf) == tf_abs:
                        match = True
                        break
            if match:
                return {
                    "agent_id": aid,
                    "agent_type": typ,
                    "idle_s": round(now - os.path.getmtime(jl)),
                    "prompt": first,
                }
        except Exception:
            continue
    return None


def collect(sdir: Path) -> dict:
    pipeline = sdir / "pipeline"

    # daemon
    daemon = {"alive": False, "pid": None, "hb_age": None}
    try:
        pid = int((sdir / "daemon.pid").read_text().strip())
        daemon["pid"] = pid
        try:
            os.kill(pid, 0)
            daemon["alive"] = True
        except OSError:
            pass
        a = _age(sdir / "daemon_heartbeat")
        if a is not None:
            daemon["hb_age"] = round(a, 1)
    except Exception:
        pass

    def role(r: str) -> dict:
        hb = pipeline / f".{r}_heartbeat.json"
        if not hb.exists():
            return {"alive": False, "age": None, "pid": None}
        d = _lj(hb) or {}
        ts = _pts(d.get("ts", 0))
        age = time.time() - ts
        rd = _lj(pipeline / f".{r}_round.json") or {}
        return {
            "alive": age < 120,
            "age": round(age, 1),
            "pid": d.get("pid"),
            "round": rd.get("round"),
            "round_age": round(time.time() - _pts(rd.get("ts", time.time())), 1) if rd else None,
        }

    # 用 JSON type 字段区分 scout/attacker：type 含 "scout" 或 "recon" 为 scout，其余为 attacker
    def _task_is_scout(path) -> bool:
        try:
            t = json.loads(path.read_text(errors="replace")).get("type", "") or ""
            return "scout" in t or "recon" in t
        except Exception:
            return False

    def qcnt(qname: str) -> dict:
        base = pipeline / qname
        def files(sub):
            p = base / sub
            return list(p.glob("*.queue.json")) if p.exists() else []
        if qname == "chase_queue":
            # chase_queue 混放 scout 和 attacker，按 type 字段拆分
            def split(sub):
                fs = files(sub)
                sc = sum(1 for f in fs if _task_is_scout(f))
                return sc, len(fs) - sc
            sc_pend, atk_pend = split("pending")
            sc_proc, atk_proc = split("processing")
            sc_done, atk_done = split("done")
            return {
                "pending":    atk_pend, "processing": atk_proc, "done": atk_done,
                "scout_pending": sc_pend, "scout_processing": sc_proc, "scout_done": sc_done,
            }
        return {"pending": len(files("pending")), "processing": len(files("processing")), "done": len(files("done"))}

    def active_q(qname: str, role: str = "scout") -> list:
        base = pipeline / qname / "processing"
        if not base.exists():
            return []
        rows = []
        for f in sorted(base.glob("*.queue.json"), key=lambda p: p.stat().st_mtime):
            is_scout = _task_is_scout(f)
            if role == "scout" and not is_scout:
                continue
            if role == "attacker" and is_scout:
                continue
            # 改81 实时口径：只列活兵认领的占位（agent 崩了的 processing 文件不上板）
            if os.path.abspath(str(f)) not in _live_tasks:
                continue
            d = _lj(f)
            if not d:
                continue
            row = {
                "file": f.name,
                "age_s": round(time.time() - f.stat().st_mtime),
                "source": (d.get("source") or "")[:12],
                "prompt": (d.get("prompt") or "")[:160],
                "has_prompt": bool(d.get("prompt")),
            }
            if role == "scout":
                row.update({
                    "seed": (d.get("seed") or d.get("seed_value") or d.get("target") or "?")[:40],
                    "dimension": (d.get("dimension") or d.get("type") or "?")[:30],
                    "generation": d.get("generation", ""),
                })
            else:
                row.update({
                    "seed": (d.get("target_url") or d.get("target") or "?")[:40],
                    "dimension": (d.get("type") or "?")[:22],
                    "generation": (d.get("severity") or "")[:9],
                    "fid": (d.get("finding_id") or d.get("id") or "")[:14],
                    "title": (d.get("title") or d.get("evidence") or "")[:60],
                })
            rows.append(row)
        return rows[:60]

    # findings board
    board = _lj(sdir / "findings_board.json") or {}
    fl = board.get("findings", [])
    if isinstance(fl, dict):
        fl = list(fl.values())
    sev_cnt: dict[str, int] = {}
    for f in fl:
        s = (f.get("severity") or "?").upper()
        sev_cnt[s] = sev_cnt.get(s, 0) + 1

    # seeds
    reg = _lj(sdir / "seed_registry.json") or {}
    seeds_map = reg.get("seeds", {})
    if isinstance(seeds_map, list):
        seeds_map = {s.get("value", str(i)): s for i, s in enumerate(seeds_map)}
    total_s = len(seeds_map)
    done_s  = sum(1 for s in seeds_map.values() if s.get("recon_status") == "done")
    td = dd = 0
    for s in seeds_map.values():
        for v in s.get("dimensions", {}).values():
            td += 1
            st = v.get("status") if isinstance(v, dict) else v
            if st in ("done", "N/A", "skipped"):
                dd += 1

    # reports
    reports: dict[str, int] = {}
    rdir = sdir / "reports"
    if rdir.exists():
        for sd in rdir.iterdir():
            if sd.is_dir():
                reports[sd.name.upper()] = len(list(sd.glob("*.md")))

    recent_rpts = []
    if rdir.exists():
        all_r = sorted(rdir.rglob("*.md"), key=lambda f: f.stat().st_mtime, reverse=True)
        for rp in all_r[:12]:
            try:
                title = rp.read_text(errors="replace").splitlines()[0].strip("# ").strip()
            except Exception:
                title = rp.name
            recent_rpts.append({
                "name": rp.stem[:20],
                "sev": rp.parent.name.upper(),
                "title": title[:90],
                "age_s": round(time.time() - rp.stat().st_mtime),
                "path": rp.relative_to(rdir).as_posix(),
            })

    # daemon alerts
    alerts = []
    try:
        lines = (sdir / "daemon.log").read_text(errors="replace").splitlines()
        bad = [l for l in lines if any(k in l for k in
               ("[WARNING]", "[ERROR]", "[RESPAWN]", "[STALL", "[REPORT-AUDIT]"))]
        strip = lambda l: re.sub(r'^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(?:,\d+)?(?: - )? ?', '', l)
        alerts = [strip(l)[:120] for l in bad[-10:]]
    except Exception:
        pass

    # oplog
    oplog = []
    try:
        lines = (sdir / "oplog.md").read_text(errors="replace").splitlines()
        oplog = [l for l in lines if l.strip()][-18:]
    except Exception:
        pass

    # 【改40】findings 全量摘要（severity 排序，evidence 截断 — 用户令：线索摘要上面板）
    _SEV_RANK = {"CRITICAL": 0, "HIGH": 1, "MEDIUM": 2, "LOW": 3, "INFO": 4, "CEILING": 5}
    fl_sorted = sorted(fl, key=lambda f: _SEV_RANK.get(
        (f.get("severity") or "?").upper(), 5))
    findings_list = [{
        "id": str(f.get("id", "")),
        "sev": (f.get("severity") or "?").upper()[:9],
        "status": str(f.get("status", ""))[:12],
        "target": str(f.get("target_url") or f.get("target") or "")[:48],
        "title": str(f.get("title") or "")[:90],
        "evidence": str(f.get("evidence") or "")[:220],
        "description": str(f.get("description") or "")[:160],
        "report": str(f.get("r0XX_ref") or "")[:40],
        "assigned": str(f.get("assigned_to") or "")[:28],
    } for f in fl_sorted[:80]]

    # 【改40】chase pending 明细（改38 severity 排序同款 — 等待队列可见）
    chase_pend_rows = []
    pdir = pipeline / "chase_queue" / "pending"
    if pdir.exists():
        pend = []
        for f in pdir.glob("*.queue.json"):
            d = _lj(f) or {}
            pend.append((_SEV_RANK.get(str(d.get("severity", "")).upper(), 5),
                         f.stat().st_mtime, f, d))
        pend.sort(key=lambda t: (t[0], t[1]))
        for rk, mt, f, d in pend[:40]:
            chase_pend_rows.append({
                "file": f.name,
                "sev": (d.get("severity") or "-")[:9],
                "fid": str(d.get("finding_id") or d.get("id") or "")[:14],
                "target": str(d.get("target_url") or d.get("target") or "?")[:38],
                "title": str(d.get("title") or d.get("evidence") or "")[:55],
                "type": str(d.get("type") or "")[:14],
                "age_s": round(time.time() - mt),
            })

    # 【改40】daemon.log 尾部（含 INFO — spawn 节奏可见）
    daemon_tail = []
    try:
        lines = (sdir / "daemon.log").read_text(errors="replace").splitlines()
        daemon_tail = [l[:160] for l in lines if l.strip()][-25:]
    except Exception:
        pass

    # 【改40】种子价值 Top 榜（复算改37 _seed_score，纯磁盘可算）
    seed_top = []
    try:
        roots = []
        for sv0, s0 in seeds_map.items():
            if s0.get("generation") == "G0" and s0.get("seed_type") == "domain":
                parts = str(sv0).lower().split(".")
                if len(parts) >= 2:
                    roots.append(".".join(parts[-2:]))
        targets = [str(f.get("target_url") or f.get("endpoint") or "").lower()
                   for f in fl if f.get("target_url") or f.get("endpoint")]
        HOT = ("admin","api","vpn","sso","login","auth","mail","exch","owa","dev",
               "test","uat","stag","internal","intranet","jenkins","docker","k8s",
               "git","portal","manage","console","dashboard","pay","billing",
               "salary","hr","erp","crm","member","user")
        def _score(sv, sobj):
            st = (sobj.get("seed_type") or "").lower()
            sc = {"domain":100,"api_endpoint":80,"port_service":60,"framework":60,
                  "ip":55,"code_repo":50,"credential":45}.get(st, 30)
            sc += {"G0":60,"G1":40,"G2":12,"G3":4}.get(sobj.get("generation","G?"), 4)
            v = str(sv).lower()
            if any(v == r or v.endswith("." + r) for r in roots): sc += 25
            if any(k in v for k in HOT): sc += 15
            sc += min(sum(1 for t in targets if v in t), 3) * 5
            dims = sobj.get("dimensions", {})
            dn = sum(1 for ds in dims.values()
                     if (ds.get("status") if isinstance(ds, dict) else ds) == "done")
            sc += min(dn, 20) * 2
            return sc
        scored = []
        for sv, sobj in seeds_map.items():
            if sobj.get("recon_status") == "done":
                continue
            dims = sobj.get("dimensions", {})
            pnd = sum(1 for ds in dims.values()
                      if (ds.get("status") if isinstance(ds, dict) else ds) == "pending")
            if pnd:
                scored.append((_score(sv, sobj), sv, sobj, pnd))
        scored.sort(key=lambda t: -t[0])
        for sc, sv, sobj, pnd in scored[:12]:
            dims = sobj.get("dimensions", {})
            dn = sum(1 for ds in dims.values()
                     if (ds.get("status") if isinstance(ds, dict) else ds) == "done")
            seed_top.append({
                "value": str(sv)[:42],
                "type": (sobj.get("seed_type") or "?")[:12],
                "gen": sobj.get("generation", "?"),
                "score": round(sc),
                "done": dn,
                "pending": pnd,
            })
    except Exception:
        pass

    # ── recon coverage + seeds breakdown ──────────────────────────────
    dim_cov: dict[str, dict] = {}
    for _sobj in seeds_map.values():
        for _dname, _dval in (_sobj.get("dimensions") or {}).items():
            if _dname not in dim_cov:
                dim_cov[_dname] = {"done": 0, "total": 0}
            dim_cov[_dname]["total"] += 1
            _st = (_dval.get("status") if isinstance(_dval, dict) else _dval) or ""
            if _st in ("done", "N/A", "skipped"):
                dim_cov[_dname]["done"] += 1
    _DIM_ORDER = ["dns","cert","ip-infra","space-engine","portscan","paths","js",
                  "fingerprint","leaks","code","osint-dorks","history","defense",
                  "supply","people","email","auth","api","api-versions","mobile"]
    dim_cov_list = sorted(
        [{"name": k, "done": v["done"], "total": v["total"],
          "pct": round(v["done"] / v["total"] * 100) if v["total"] else 0}
         for k, v in dim_cov.items()],
        key=lambda x: _DIM_ORDER.index(x["name"]) if x["name"] in _DIM_ORDER else 99
    )
    gen_cnt:    dict[str, int] = {}
    type_cnt:   dict[str, int] = {}
    status_cnt: dict[str, int] = {}
    seeds_list = []
    for _sobj in seeds_map.values():
        _g = _sobj.get("generation") or "?"
        gen_cnt[_g] = gen_cnt.get(_g, 0) + 1
        _t = _sobj.get("seed_type") or "unknown"
        type_cnt[_t] = type_cnt.get(_t, 0) + 1
        _s = _sobj.get("recon_status") or "pending"
        status_cnt[_s] = status_cnt.get(_s, 0) + 1
        # 每个种子的维度完成数
        _dims = _sobj.get("dimensions") or {}
        _dd = sum(1 for _dv in _dims.values()
                  if ((_dv.get("status") if isinstance(_dv, dict) else _dv) or "") in ("done","N/A","skipped"))
        _dt = len(_dims)
        seeds_list.append({
            "value":   (_sobj.get("value") or _sobj.get("seed") or "")[:80],
            "type":    _t,
            "gen":     _g,
            "status":  _s,
            "dd":      _dd,
            "dt":      _dt,
            "added":   (_sobj.get("added_at") or "")[:10],
            "source":  (_sobj.get("source") or "")[:20],
        })
    seeds_list.sort(key=lambda x: (x["gen"], x["value"]))

    # ── 改81 实时兵力：占位文件只涨不跌（claim 了没 spawn / agent 崩了没人收
    #    都会一直躺在 processing/），并发数与在板明细一律以会话 subagents 实测为准 ──
    try:
        _sd = agent_slots.find_subagents_dir(str(sdir)) or ""
        # 兜底全局扫会串到别的项目 —— slug 不匹配时不再直接清零，改为按 TASK_FILE 归属计数
        if agent_slots._slug(str(sdir)) in _sd:
            slot = agent_slots.counts(str(sdir))
        else:
            slot = _own_slot_counts(sdir)
    except Exception:
        slot = {}
    try:
        _live_tasks = agent_slots._active_task_files(str(sdir), agent_slots.active_agents(str(sdir))) \
                    | agent_slots._live_worker_tasks(str(sdir)) \
                    | agent_slots._reserved_requests(str(sdir))
        # 改51 spawn 解耦：attacker 首条 prompt 的 TASK_FILE 指向 spawn.json（随后被挪进 done/），
        # 必须按文件名在 spawn_requests 三阶段里找回它认领的 queue 占位，否则 Active Attackers 恒 0
        _sr_base = Path(sdir) / "pipeline" / "spawn_requests"
        for _p in list(_live_tasks):
            if os.sep + "spawn_requests" + os.sep not in _p:
                continue
            _nm = os.path.basename(_p)
            for _stage in ("pending", "processing", "done"):
                try:
                    _tf = json.loads((_sr_base / _stage / _nm).read_text()).get("task_file")
                except Exception:
                    continue
                if _tf:
                    _live_tasks.add(os.path.abspath(_tf))
                    break
    except Exception:
        _live_tasks = set()

    return {
        "ts": time.time(),
        "sdir": str(sdir),
        "daemon": daemon,
        # 改36 已退役：coordinator 角色不再被任何路径 spawn，前端显示"已退役"而非故障"离线"
        "coordinator": {**role("coordinator"), "retired": True},
        "dispatcher":  role("dispatcher"),
        "queues": (lambda sq=qcnt("scout_queue"), cq=qcnt("chase_queue"): {
            "scout": {
                # processing = 实时真兵数（agent_slots 实测），非占位文件数
                "processing": slot.get("scout", 0),
                "pending":    sq["pending"]    + cq.get("scout_pending", 0),
                "done":       sq["done"]       + cq.get("scout_done", 0),
            },
            "chase": {
                "processing": slot.get("attacker", 0),
                "pending":    cq["pending"],
                "done":       cq["done"],
            },
        })(),
        "findings": {"total": len(fl), "counts": sev_cnt},
        "seeds": {"total": total_s, "done": done_s, "total_dims": td, "done_dims": dd},
        "active_scouts":   active_q("scout_queue", "scout") + active_q("chase_queue", "scout"),
        "active_attackers": active_q("chase_queue", "attacker"),
        "reports": reports,
        "recent_reports": recent_rpts,
        "alerts": alerts,
        "oplog": oplog,
        "findings_list": findings_list,
        "chase_pending": chase_pend_rows,
        "daemon_tail": daemon_tail,
        "seed_top": seed_top,
        "seeds_list": seeds_list,
        "dim_coverage": dim_cov_list,
        "seeds_by_gen": gen_cnt,
        "seeds_by_type": type_cnt,
        "seeds_by_status": status_cnt,
    }

def discover_projects() -> list[str]:
    found = []
    for root in SCAN_ROOTS:
        p = Path(root)
        if not p.exists():
            continue
        for sub in sorted(p.iterdir()):
            if sub.is_dir() and ((sub / "daemon.pid").exists() or (sub / "seed_registry.json").exists()):
                found.append(str(sub))
    return found

# ── inotify ───────────────────────────────────────────────────────────────────
_libc = ctypes.CDLL("libc.so.6", use_errno=True)

IN_MASK = (
    0x00000002 |  # IN_MODIFY
    0x00000100 |  # IN_CREATE
    0x00000200 |  # IN_DELETE
    0x00000040 |  # IN_MOVED_FROM
    0x00000080    # IN_MOVED_TO
)

def _inotify_dirs(sdir: Path) -> list[Path]:
    pipeline = sdir / "pipeline"
    dirs = [sdir, pipeline]
    for q in ("scout_queue", "chase_queue"):
        for sub in ("pending", "processing", "done"):
            dirs.append(pipeline / q / sub)
    for sev in ("CRITICAL", "HIGH", "MEDIUM", "LOW", "INFO"):
        dirs.append(sdir / "reports" / sev)
    return dirs

def _drain(fd: int):
    try:
        while True:
            os.read(fd, 4096)
    except BlockingIOError:
        pass

# ── SSE 广播器 ────────────────────────────────────────────────────────────────
class Broadcaster:
    def __init__(self):
        self._subs: set[queue.Queue] = set()
        self._lock = threading.Lock()

    def subscribe(self) -> queue.Queue:
        q: queue.Queue = queue.Queue(maxsize=8)
        with self._lock:
            self._subs.add(q)
        return q

    def unsubscribe(self, q: queue.Queue):
        with self._lock:
            self._subs.discard(q)

    def publish(self, payload: str):
        with self._lock:
            dead = []
            for q in self._subs:
                try:
                    q.put_nowait(payload)
                except queue.Full:
                    dead.append(q)
            for q in dead:
                self._subs.discard(q)

    @property
    def count(self) -> int:
        with self._lock:
            return len(self._subs)

BCAST = Broadcaster()

# ── Inotify 监控线程 ──────────────────────────────────────────────────────────
class WatchThread(threading.Thread):
    def __init__(self):
        super().__init__(daemon=True, name="inotify-watcher")
        self._sdir: Path | None = None
        self._lock = threading.Lock()
        self._wake_r, self._wake_w = os.pipe()

    def set_sdir(self, sdir: Path | None):
        with self._lock:
            self._sdir = sdir
        os.write(self._wake_w, b"\x00")  # 踢醒循环

    def _push(self, sdir: Path):
        try:
            data = collect(sdir)
            payload = json.dumps(data, ensure_ascii=False)
            BCAST.publish(payload)
        except Exception as e:
            pass

    def run(self):
        while True:
            with self._lock:
                sdir = self._sdir

            if sdir is None or not sdir.exists():
                # 等待 sdir 设置
                select.select([self._wake_r], [], [], 2.0)
                try:
                    os.read(self._wake_r, 64)
                except BlockingIOError:
                    pass
                continue

            # 建立 inotify fd
            fd = _libc.inotify_init1(os.O_NONBLOCK)
            if fd < 0:
                time.sleep(2)
                continue

            for d in _inotify_dirs(sdir):
                if d.exists():
                    _libc.inotify_add_watch(fd, str(d).encode(), IN_MASK)

            self._push(sdir)  # 初始推送

            try:
                while True:
                    with self._lock:
                        cur = self._sdir
                    if cur != sdir:
                        break  # sdir 已切换，重建 fd

                    ready, _, _ = select.select([fd, self._wake_r], [], [], HEARTBEAT)
                    if self._wake_r in ready:
                        try:
                            os.read(self._wake_r, 64)
                        except BlockingIOError:
                            pass

                    if ready:
                        _drain(fd)
                        time.sleep(DEBOUNCE)
                        _drain(fd)

                    self._push(sdir)
            finally:
                os.close(fd)

WATCHER = WatchThread()

# ── HTML 模板 ─────────────────────────────────────────────────────────────────
LOGIN_HTML = r"""<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>XJ Watch · Login</title>
<style>
*{box-sizing:border-box;margin:0;padding:0}
body{background:#08090f;color:#dce6f5;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',sans-serif;
     display:flex;align-items:center;justify-content:center;min-height:100vh;position:relative}
body::before{content:'';position:fixed;inset:0;
  background-image:radial-gradient(circle,rgba(79,158,255,.07) 1px,transparent 1px);
  background-size:28px 28px;pointer-events:none}
body::after{content:'';position:fixed;inset:0;
  background:radial-gradient(ellipse 80% 60% at 50% 0%,rgba(79,158,255,.06),transparent);
  pointer-events:none}
.card{background:rgba(13,17,23,.97);border:1px solid rgba(79,158,255,.18);border-radius:14px;
      padding:44px 40px;width:380px;position:relative;z-index:1;
      box-shadow:0 0 0 1px rgba(79,158,255,.04),0 24px 64px rgba(0,0,0,.7),0 0 60px rgba(79,158,255,.04)}
.logo{display:flex;align-items:center;gap:10px;margin-bottom:36px;justify-content:center}
.logo-icon{font-size:28px;filter:drop-shadow(0 0 12px rgba(79,158,255,.5))}
.logo-text{font-size:22px;font-weight:700;letter-spacing:-.5px}
.logo-text span{color:#4f9eff;text-shadow:0 0 20px rgba(79,158,255,.4)}
label{display:block;font-size:11px;color:#8899b4;margin-bottom:6px;text-transform:uppercase;letter-spacing:.6px;font-weight:600}
input{width:100%;background:#0d1117;border:1px solid #1e2d45;border-radius:8px;padding:11px 14px;
      color:#dce6f5;font-size:14px;outline:none;transition:all .2s}
input:focus{border-color:#4f9eff;box-shadow:0 0 0 3px rgba(79,158,255,.12),0 0 16px rgba(79,158,255,.06)}
.field{margin-bottom:18px}
.btn{width:100%;background:linear-gradient(135deg,#1557d6,#4f9eff);border:none;border-radius:8px;
     padding:12px;color:#fff;font-size:14px;font-weight:600;cursor:pointer;transition:all .2s;margin-top:6px;
     box-shadow:0 4px 20px rgba(79,158,255,.28);letter-spacing:.3px}
.btn:hover{transform:translateY(-1px);box-shadow:0 6px 28px rgba(79,158,255,.38)}
.btn:active{transform:translateY(0)}
.err{background:rgba(255,45,85,.1);border:1px solid rgba(255,45,85,.3);border-radius:8px;
     padding:10px 14px;font-size:13px;color:#ff2d55;margin-bottom:16px;display:none}
.err.show{display:block}
</style>
</head>
<body>
<div class="card">
  <div class="logo"><span class="logo-icon">⚡</span><span class="logo-text">XJ <span>Watch</span></span></div>
  <div class="err" id="err">Invalid username or password</div>
  <form method="post" action="/login">
    <div class="field"><label>Username</label><input name="username" autofocus autocomplete="username"></div>
    <div class="field"><label>Password</label><input name="password" type="password" autocomplete="current-password"></div>
    <button class="btn" type="submit">Sign In</button>
  </form>
</div>
<script>
const p=new URLSearchParams(location.search);
if(p.get('err'))document.getElementById('err').classList.add('show');
</script>
</body></html>"""

DASHBOARD_HTML = r"""<!DOCTYPE html>
<html lang="zh">
<head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>XJ Watch</title>
<style>
:root{
  --bg:#07080e;--bg2:#0c1018;--bg3:#111720;--bg4:#17202e;
  --border:#1c2a3e;--border2:#121a27;
  --text:#d8e4f0;--text2:#7a90ad;--text3:#4a5f78;
  --blue:#4a9eff;--green:#1ec876;--red:#ff3b5c;
  --yellow:#e8a020;--orange:#ff6b2b;--purple:#9d7aff;
  --crit:#ff3b5c;--high:#ff6b2b;--med:#e8a020;--low:#4a9eff;--info:#1ec876;
  --mono:'SF Mono',SFMono-Regular,Consolas,monospace;
  --topbar-h:52px;--tab-h:40px;
}
*{box-sizing:border-box;margin:0;padding:0}
html,body{height:100%}
body{background:var(--bg);color:var(--text);
     font-family:-apple-system,BlinkMacSystemFont,'Segoe UI','Helvetica Neue',sans-serif;
     font-size:13px;line-height:1.5;display:flex;flex-direction:column;overflow:hidden}

/* ── Topbar ── */
#topbar{height:var(--topbar-h);background:rgba(7,8,14,.9);
        backdrop-filter:blur(20px);-webkit-backdrop-filter:blur(20px);
        border-bottom:1px solid rgba(74,158,255,.1);
        padding:0 18px;display:flex;align-items:center;gap:14px;flex-shrink:0;z-index:200;
        box-shadow:0 1px 24px rgba(0,0,0,.5)}
.logo{font-size:15px;font-weight:700;letter-spacing:-.3px;white-space:nowrap;display:flex;align-items:center;gap:6px}
.logo-accent{color:var(--blue);text-shadow:0 0 14px rgba(74,158,255,.4)}
.proj-wrap{position:relative;flex:1;max-width:480px}
#proj-input{width:100%;background:rgba(7,8,14,.7);border:1px solid var(--border);border-radius:7px;
            padding:6px 10px;color:var(--text);font-size:11.5px;font-family:var(--mono);
            outline:none;transition:border .2s}
#proj-input:focus{border-color:var(--blue);box-shadow:0 0 0 3px rgba(74,158,255,.08)}
#proj-suggestions{position:absolute;top:calc(100% + 4px);left:0;right:0;
                   background:var(--bg2);border:1px solid var(--border);border-radius:8px;
                   z-index:300;max-height:180px;overflow-y:auto;display:none;
                   box-shadow:0 8px 32px rgba(0,0,0,.7)}
.sug-item{padding:7px 10px;font-size:11.5px;font-family:var(--mono);cursor:pointer;color:var(--text)}
.sug-item:hover{background:var(--bg3)}
.btn-sw{background:linear-gradient(135deg,#1252c8,#4a9eff);border:none;border-radius:7px;
        padding:6px 13px;color:#fff;font-size:12px;font-weight:600;cursor:pointer;
        box-shadow:0 2px 10px rgba(74,158,255,.22);transition:opacity .15s,box-shadow .15s;white-space:nowrap}
.btn-sw:hover{opacity:.88;box-shadow:0 3px 14px rgba(74,158,255,.32)}
.spacer{flex:1}
#conn-pill{display:flex;align-items:center;gap:5px;font-size:11px;color:var(--text3);
           padding:4px 9px;border-radius:12px;background:var(--bg3);border:1px solid var(--border)}
.dot{width:6px;height:6px;border-radius:50%;background:var(--text3);flex-shrink:0;transition:background .3s}
.dot.live{background:var(--green);box-shadow:0 0 5px rgba(30,200,118,.5);animation:dp 2s infinite}
.dot.dead{background:var(--red)}
@keyframes dp{0%,100%{box-shadow:0 0 5px rgba(30,200,118,.5)}50%{box-shadow:0 0 10px rgba(30,200,118,.7)}}
#last-upd{font-size:10px;color:var(--text3);font-family:var(--mono)}
.a-logout{color:var(--text3);text-decoration:none;font-size:11.5px;padding:4px 8px;
           border-radius:6px;border:1px solid transparent;transition:all .15s}
.a-logout:hover{color:var(--red);border-color:rgba(255,59,92,.25);background:rgba(255,59,92,.06)}

/* ── Tab Bar ── */
#tabbar{height:var(--tab-h);background:var(--bg2);border-bottom:1px solid var(--border2);
        display:flex;align-items:stretch;padding:0 18px;gap:2px;flex-shrink:0}
.tab{display:flex;align-items:center;gap:6px;padding:0 14px;font-size:12px;font-weight:600;
     color:var(--text3);cursor:pointer;border-bottom:2px solid transparent;
     transition:color .15s,border-color .15s;white-space:nowrap;user-select:none}
.tab:hover{color:var(--text2)}
.tab.active{color:var(--blue);border-bottom-color:var(--blue)}
.tab-badge{background:var(--bg3);border-radius:8px;padding:1px 6px;
           font-size:9.5px;font-weight:700;color:var(--text3)}
.tab.active .tab-badge{background:rgba(74,158,255,.15);color:var(--blue)}
.tab-badge.alert{background:rgba(255,59,92,.15);color:var(--crit)}

/* ── Pages ── */
#pages{flex:1;overflow:hidden;position:relative}
.page{position:absolute;inset:0;overflow-y:auto;overflow-x:hidden;display:none}
.page.active{display:block}
.page-inner{padding:14px 16px 28px;display:flex;flex-direction:column;gap:11px}

/* ── Scrollbars ── */
::-webkit-scrollbar{width:5px;height:5px}
::-webkit-scrollbar-track{background:transparent}
::-webkit-scrollbar-thumb{background:var(--border);border-radius:3px}
::-webkit-scrollbar-thumb:hover{background:var(--text3)}

/* ── KPI strip ── */
.kpi-strip{display:grid;gap:9px}
.kpi-strip.col6{grid-template-columns:repeat(6,1fr)}
.kpi-strip.col4{grid-template-columns:repeat(4,1fr)}
.kpi-strip.col3{grid-template-columns:repeat(3,1fr)}
.kpi{background:var(--bg2);border:1px solid var(--border);border-radius:9px;
     padding:13px 15px 11px;display:flex;flex-direction:column;gap:2px;
     position:relative;overflow:hidden;transition:border-color .2s}
.kpi::before{content:'';position:absolute;top:0;left:0;right:0;height:2px;
             background:linear-gradient(90deg,transparent,var(--kpi-accent,var(--blue)),transparent);
             opacity:0;transition:opacity .25s}
.kpi:hover{border-color:rgba(74,158,255,.25)}.kpi:hover::before{opacity:.8}
.k-lbl{font-size:9.5px;color:var(--text3);text-transform:uppercase;letter-spacing:.8px;font-weight:700}
.k-val{font-size:26px;font-weight:700;line-height:1.2;font-variant-numeric:tabular-nums;letter-spacing:-.5px}
.k-val.z{color:var(--text3)}
.k-sub{font-size:10px;color:var(--text3);font-family:var(--mono);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.kpi.c-red{--kpi-accent:var(--crit)} .kpi.c-red .k-val{color:var(--crit)}
.kpi.c-orange{--kpi-accent:var(--orange)} .kpi.c-orange .k-val{color:var(--orange)}
.kpi.c-green{--kpi-accent:var(--green)} .kpi.c-green .k-val{color:var(--green);text-shadow:0 0 12px rgba(30,200,118,.2)}
.kpi.c-blue{--kpi-accent:var(--blue)} .kpi.c-blue .k-val{color:var(--blue)}

/* ── Cards ── */
.card{background:var(--bg2);border:1px solid var(--border);border-radius:9px;overflow:hidden}
.card.al{border-left:2px solid var(--card-al,var(--border))}
.al-blue{--card-al:rgba(74,158,255,.5)} .al-green{--card-al:rgba(30,200,118,.45)}
.al-orange{--card-al:rgba(232,160,32,.45)} .al-purple{--card-al:rgba(157,122,255,.45)}
.al-red{--card-al:rgba(255,59,92,.45)}
.hd{padding:9px 13px;border-bottom:1px solid var(--border2);
    font-size:9.5px;font-weight:700;text-transform:uppercase;letter-spacing:.9px;
    color:var(--text3);display:flex;align-items:center;gap:7px;
    background:linear-gradient(180deg,rgba(23,32,46,.5),transparent)}
.hd .badge{background:var(--bg3);border:1px solid var(--border2);border-radius:8px;
           padding:1px 7px;font-size:9px;font-weight:700;color:var(--text3)}
.bd{padding:11px 13px}

/* ── 2-col / 3-col grid ── */
.g2{display:grid;grid-template-columns:1fr 1fr;gap:11px}
.g3{display:grid;grid-template-columns:1fr 1fr 1fr;gap:11px}
.g13{display:grid;grid-template-columns:1fr 3fr;gap:11px}
.g31{display:grid;grid-template-columns:3fr 1fr;gap:11px}

/* ── Role chips ── */
.roles{display:grid;grid-template-columns:repeat(3,1fr);gap:9px}
.rc{background:var(--bg3);border:1px solid var(--border);border-radius:9px;
    padding:10px 13px;display:flex;align-items:center;gap:8px}
.rc.dead{border-color:rgba(255,59,92,.22);background:rgba(255,59,92,.02)}
.rc-name{font-size:12px;font-weight:700;flex:1}
.rc-st{font-size:11px;font-weight:600}
.rc-meta{font-size:10px;color:var(--text3);font-family:var(--mono)}

/* ── Queue rows ── */
.qrow{display:grid;grid-template-columns:72px 1fr 36px;align-items:center;gap:10px;padding:6px 0}
.qrow+.qrow{border-top:1px solid var(--border2)}
.qn{display:flex;align-items:center;gap:12px}
.qnv{font-size:14px;font-weight:700;font-variant-numeric:tabular-nums}
.qnl{font-size:9.5px;color:var(--text3)}
.qbar{flex:1;height:4px;background:var(--bg);border-radius:2px;overflow:hidden}
.qbf{height:100%;border-radius:2px;transition:width .5s;
     background:linear-gradient(90deg,#1252c8,#4a9eff,#1252c8);background-size:200% 100%;
     animation:bsh 2.5s linear infinite}
.qbf.chase{background:linear-gradient(90deg,#4c1d95,#9d7aff,#4c1d95);background-size:200% 100%}
@keyframes bsh{0%{background-position:200% 0}100%{background-position:-200% 0}}
.q-pct{font-size:10px;color:var(--text3);font-family:var(--mono);text-align:right}
.q-name{font-size:11px;font-weight:600;color:var(--text2)}

/* ── Sev badges ── */
.sev{padding:2px 8px;border-radius:7px;font-size:9.5px;font-weight:700;letter-spacing:.3px;flex-shrink:0}
.sev.CRITICAL{background:rgba(255,59,92,.16);color:var(--crit);box-shadow:0 0 8px rgba(255,59,92,.15)}
.sev.HIGH{background:rgba(255,107,43,.13);color:var(--high)}
.sev.MEDIUM{background:rgba(232,160,32,.11);color:var(--med)}
.sev.LOW{background:rgba(74,158,255,.1);color:var(--low)}
.sev.INFO{background:rgba(30,200,118,.1);color:var(--info)}
.sev.CEILING{background:rgba(74,158,255,.1);color:var(--blue)}
.sev-strip{display:flex;gap:7px;flex-wrap:wrap}
.sbig{padding:4px 12px;border-radius:10px;font-size:12px;font-weight:700}
.sbig.CRITICAL{background:rgba(255,59,92,.15);color:var(--crit);border:1px solid rgba(255,59,92,.3);
               box-shadow:0 0 12px rgba(255,59,92,.15)}
.sbig.HIGH{background:rgba(255,107,43,.12);color:var(--high);border:1px solid rgba(255,107,43,.28)}
.sbig.MEDIUM{background:rgba(232,160,32,.1);color:var(--med);border:1px solid rgba(232,160,32,.28)}
.sbig.LOW{background:rgba(74,158,255,.09);color:var(--low);border:1px solid rgba(74,158,255,.22)}
.sbig.INFO{background:rgba(30,200,118,.09);color:var(--info);border:1px solid rgba(30,200,118,.22)}

/* ── Status badge ── */
.st{display:inline-block;font-size:8.5px;font-weight:700;padding:1px 5px;border-radius:5px;letter-spacing:.3px}
.st.verified{background:rgba(30,200,118,.14);color:var(--green)}
.st.exploited{background:rgba(157,122,255,.16);color:var(--purple)}
.st.ceiling,.st.exhausted{background:rgba(74,158,255,.1);color:var(--blue)}
.st.unverified{background:var(--bg3);color:var(--text3)}
.st.needs_validation{background:rgba(232,160,32,.12);color:var(--yellow)}
.st.false_positive{background:rgba(255,59,92,.1);color:var(--red)}

/* ── Tables ── */
table{width:100%;border-collapse:collapse;font-size:11.5px;table-layout:fixed}
thead th{color:var(--text3);font-weight:700;text-align:left;padding:7px 11px;
         border-bottom:1px solid var(--border);font-size:9px;text-transform:uppercase;letter-spacing:.6px;
         white-space:nowrap;background:rgba(17,23,32,.6)}
tbody tr{border-bottom:1px solid var(--border2)}
tbody tr:last-child{border:none}
tbody tr:nth-child(even){background:rgba(23,32,46,.3)}
tbody tr.rowclick{cursor:pointer}
tbody tr.rowclick:hover{background:rgba(74,158,255,.07)!important}
tbody td{padding:7px 11px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
td.m{font-family:var(--mono);font-size:10.5px}
td.dim{color:var(--text3);font-size:10.5px}
td.age{font-family:var(--mono);font-size:10.5px;color:var(--text3);text-align:right}
tr.detail-row>td{padding:0!important}
.detail-box{background:rgba(4,6,11,.7);padding:9px 11px;border-top:1px solid var(--border2)}
.prompt-pre{font-family:var(--mono);font-size:10px;line-height:1.6;color:var(--text2);
             white-space:pre-wrap;word-break:break-word;max-height:220px;overflow-y:auto;
             border-left:2px solid var(--blue);padding-left:9px;margin:0}
.detail-kv{font-size:10.5px;color:var(--text2);line-height:1.7;word-break:break-word;white-space:pre-wrap}
.detail-kv b{color:var(--text);font-weight:600}

/* ── Seed progress bar ── */
.seed-bar-wrap{margin-top:12px}
.bar-hd{display:flex;justify-content:space-between;margin-bottom:5px}
.bar-hd .lbl{font-size:9.5px;color:var(--text3);text-transform:uppercase;letter-spacing:.6px;font-weight:700}
.bar-hd .pct{font-size:12px;font-weight:700;color:var(--green);font-variant-numeric:tabular-nums}
.bigbar{height:7px;background:var(--bg);border-radius:4px;overflow:hidden}
.bigbar-fill{height:100%;border-radius:4px;transition:width .6s;
             background:linear-gradient(90deg,#073d1a,#1ec876,#073d1a);background-size:200% 100%;
             animation:bsh 2.5s linear infinite}
.bar-meta{font-size:10px;color:var(--text3);margin-top:4px;font-family:var(--mono)}

/* ── Recon dim grid ── */
.dim-grid{display:grid;grid-template-columns:repeat(5,1fr);gap:7px}
.di{display:flex;flex-direction:column;gap:3px;padding:8px 10px;
    background:var(--bg3);border:1px solid var(--border);border-radius:8px;
    transition:border-color .15s}
.di:hover{border-color:rgba(74,158,255,.28)}
.di.done{border-color:rgba(30,200,118,.22)}
.di-name{font-size:10px;color:var(--text2);font-weight:600;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.di-row{display:flex;align-items:center;gap:5px;margin-top:1px}
.di-bar{flex:1;height:3px;background:var(--bg);border-radius:2px;overflow:hidden}
.di-fill{height:100%;border-radius:2px;transition:width .5s}
.di-fill.p100{background:var(--green)}.di-fill.p75{background:var(--blue)}
.di-fill.p50{background:var(--yellow)}.di-fill.p25{background:var(--orange)}.di-fill.p0{background:var(--border)}
.di-pct{font-size:9px;color:var(--text3);font-family:var(--mono);min-width:24px;text-align:right}
.di-cnt{font-size:9px;color:var(--text3);font-family:var(--mono)}

/* ── Stat bars (gen/type) ── */
.stat-row{display:flex;align-items:center;gap:8px;margin-bottom:5px}
.stat-row:last-child{margin:0}
.stat-nm{font-size:10.5px;color:var(--text2);min-width:76px;font-family:var(--mono);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.stat-bar{flex:1;height:4px;background:var(--bg);border-radius:2px;overflow:hidden}
.stat-fill{height:100%;border-radius:2px;transition:width .5s}
.stat-n{font-size:10.5px;color:var(--text3);font-family:var(--mono);min-width:22px;text-align:right}
.stat-gh{font-size:9px;color:var(--text3);text-transform:uppercase;letter-spacing:.7px;font-weight:700;margin-bottom:6px}

/* ── Findings list ── */
.fl-row{display:flex;align-items:flex-start;gap:8px;padding:7px 0;border-bottom:1px solid var(--border2)}
.fl-row:last-child{border:none}
.fl-right{flex:1;min-width:0}
.fl-title{font-size:12px;color:var(--text);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.fl-meta{font-size:10px;color:var(--text3);font-family:var(--mono);margin-top:2px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.fl-detail{margin-top:6px;padding:8px 10px;background:rgba(4,6,11,.6);border-radius:6px;
           border-left:2px solid var(--border);display:none}
.fl-detail.open{display:block}
.fl-detail pre{font-family:var(--mono);font-size:10px;color:var(--text2);white-space:pre-wrap;word-break:break-word;line-height:1.6}

/* ── Log box ── */
.logbox{background:rgba(4,6,11,.7);border:1px solid var(--border2);border-radius:7px;
        padding:9px 11px;font-family:var(--mono);font-size:10.5px;line-height:1.8;
        max-height:280px;overflow-y:auto}
.lg{white-space:pre-wrap;word-break:break-word;color:var(--text2);padding-left:58px;text-indent:-58px}
.lg-ts{color:var(--text3);margin-right:6px}
.lg-h{color:var(--text);font-weight:700}
.lg-li{color:var(--text3)}
.lg.err{color:var(--crit)}.lg.warn{color:var(--yellow)}.lg.ok{color:var(--green)}

/* ── Alert items ── */
.al-item{display:flex;align-items:flex-start;gap:7px;padding:6px 9px;border-radius:7px;
         font-size:10.5px;font-family:var(--mono);margin-bottom:5px;line-height:1.6;word-break:break-word}
.al-item:last-child{margin:0}
.al-item.warn{background:rgba(232,160,32,.07);border:1px solid rgba(232,160,32,.18)}
.al-item.err{background:rgba(255,59,92,.07);border:1px solid rgba(255,59,92,.18)}
.al-tag{font-size:8.5px;font-weight:700;padding:1px 5px;border-radius:5px;flex-shrink:0;margin-top:2px}
.al-tag.warn{background:rgba(232,160,32,.18);color:var(--yellow)}
.al-tag.err{background:rgba(255,59,92,.18);color:var(--crit)}
.al-body.warn{color:var(--yellow)}.al-body.err{color:var(--crit)}

/* ── Report rows ── */
.rpt-row{display:flex;align-items:center;gap:8px;padding:6px 0;border-bottom:1px solid var(--border2);cursor:pointer}
.rpt-row:last-child{border:none}
.rpt-row:hover{background:rgba(74,158,255,.07)}
.rpt-name{font-size:10px;font-family:var(--mono);color:var(--text3);max-width:90px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.rpt-title{flex:1;font-size:11.5px;color:var(--text);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;min-width:0}
.rpt-age{font-size:10px;color:var(--text3);font-family:var(--mono)}

/* ── 全文弹层（报告全文 / 任务全文） ── */
.ov-mask{position:fixed;inset:0;background:rgba(0,0,0,.62);backdrop-filter:blur(3px);z-index:80;display:none;align-items:center;justify-content:center;padding:24px}
.ov-mask.on{display:flex}
.ov-box{background:#0b0f16;border:1px solid rgba(79,158,255,.25);border-radius:12px;width:min(1060px,94vw);max-height:90vh;display:flex;flex-direction:column;box-shadow:0 24px 80px rgba(0,0,0,.72)}
.ov-hd{display:flex;align-items:center;gap:10px;padding:11px 16px;border-bottom:1px solid var(--border2);flex-shrink:0}
.ov-hd .t{flex:1;font-size:13px;font-weight:700;color:var(--text);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.ov-hd .x{background:none;border:1px solid var(--border2);color:var(--text3);border-radius:6px;padding:3px 10px;cursor:pointer;font-size:12px}
.ov-hd .x:hover{color:var(--text);border-color:var(--blue)}
.ov-bd{padding:14px 18px;overflow:auto;font-size:12.5px;line-height:1.7;color:var(--text2)}
.ov-bd .meta{font-size:10.5px;color:var(--text3);font-family:var(--mono);margin-bottom:12px;word-break:break-all}
.ov-bd pre.md{white-space:pre-wrap;word-break:break-word;font-family:var(--mono);font-size:11.5px;color:var(--text2);background:rgba(4,6,11,.6);border:1px solid var(--border2);border-radius:8px;padding:10px 12px;margin:6px 0;overflow-x:auto}

/* ── Flash ── */
@keyframes flash{0%{background:rgba(74,158,255,.18)}100%{background:transparent}}
.flash{animation:flash .5s ease-out;border-radius:3px}

/* ── No-proj ── */
#no-proj{flex:1;display:none;align-items:center;justify-content:center;flex-direction:column;gap:12px;color:var(--text3)}
#no-proj .np-icon{font-size:44px;opacity:.4}

/* ── Empty ── */
.empty{color:var(--text3);font-size:11.5px;text-align:center;padding:16px 0}

/* ── Seeds table ── */
.pg-btn{background:var(--bg3);border:1px solid var(--border);border-radius:6px;padding:3px 10px;
        color:var(--text2);font-size:11px;cursor:pointer;transition:all .15s}
.pg-btn:hover:not(:disabled){background:var(--bg4);border-color:var(--blue);color:var(--blue)}
.pg-btn:disabled{opacity:.35;cursor:default}
.pg-num{background:var(--bg3);border:1px solid var(--border);border-radius:6px;padding:3px 8px;
        color:var(--text2);font-size:11px;cursor:pointer;min-width:28px;text-align:center;transition:all .15s}
.pg-num:hover{border-color:var(--blue);color:var(--blue)}
.pg-num.active{background:var(--blue);border-color:var(--blue);color:#fff;font-weight:700}
th.sortable{cursor:pointer;user-select:none}
th.sortable:hover{color:var(--text);background:rgba(79,158,255,.06)}
th.sort-asc::after{content:' ▲';font-size:9px;color:var(--blue)}
th.sort-desc::after{content:' ▼';font-size:9px;color:var(--blue)}
.seed-val{font-family:var(--mono);font-size:11.5px;color:var(--text);max-width:260px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.type-pill{display:inline-block;font-size:9.5px;font-weight:700;padding:1px 7px;border-radius:10px;letter-spacing:.3px}
.type-pill.domain{background:rgba(79,158,255,.15);color:var(--blue);border:1px solid rgba(79,158,255,.3)}
.type-pill.ip{background:rgba(33,208,122,.12);color:var(--green);border:1px solid rgba(33,208,122,.25)}
.type-pill.unknown,.type-pill.other{background:var(--bg3);color:var(--text3);border:1px solid var(--border)}
.gen-pill{display:inline-block;font-size:10px;font-weight:700;font-family:var(--mono);padding:1px 6px;border-radius:6px}
.gen-pill.G0{background:rgba(79,158,255,.15);color:var(--blue)}
.gen-pill.G1{background:rgba(33,208,122,.15);color:var(--green)}
.gen-pill.G2{background:rgba(245,166,35,.13);color:var(--yellow)}
.gen-pill.G3{background:rgba(255,122,47,.12);color:var(--orange)}
.gen-pill.other{background:var(--bg3);color:var(--text3)}
.st-pill{display:inline-block;font-size:9.5px;font-weight:700;padding:1px 7px;border-radius:10px;letter-spacing:.3px}
.st-pill.done{background:rgba(33,208,122,.13);color:var(--green);border:1px solid rgba(33,208,122,.25)}
.st-pill.pending{background:var(--bg3);color:var(--text3);border:1px solid var(--border)}
.st-pill.running{background:rgba(245,166,35,.12);color:var(--yellow);border:1px solid rgba(245,166,35,.25)}
.dim-mini-wrap{display:flex;align-items:center;gap:6px}
.dim-mini-bar{flex:1;height:5px;background:var(--bg);border-radius:3px;overflow:hidden;min-width:40px}
.dim-mini-fill{height:100%;border-radius:3px;transition:width .5s}
.dim-mini-fill.p100{background:var(--green);box-shadow:0 0 4px rgba(33,208,122,.25)}
.dim-mini-fill.p75{background:var(--blue)}
.dim-mini-fill.p50{background:var(--yellow)}
.dim-mini-fill.p25{background:var(--orange)}
.dim-mini-fill.p0{background:var(--border)}
.dim-mini-txt{font-size:10.5px;color:var(--text3);font-family:var(--mono);white-space:nowrap;font-variant-numeric:tabular-nums}
.src-txt{font-size:10.5px;color:var(--text3);font-family:var(--mono);max-width:80px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.date-txt{font-size:10.5px;color:var(--text3);font-family:var(--mono)}

/* ── Responsive ── */
@media(max-width:1100px){
  .kpi-strip.col6{grid-template-columns:repeat(3,1fr)}
  .g2,.g3,.g13,.g31{grid-template-columns:1fr}
  .dim-grid{grid-template-columns:repeat(3,1fr)}
  .roles{grid-template-columns:1fr}
}
@media(max-width:700px){.dim-grid{grid-template-columns:repeat(2,1fr)}}
</style>
</head>
<body>

<!-- Topbar -->
<div id="topbar">
  <div class="logo">⚡ <span class="logo-accent">XJ</span> Watch</div>
  <div class="proj-wrap">
    <input id="proj-input" type="text" placeholder="/root/deep/yb12" autocomplete="off"
           oninput="onInp()" onkeydown="onKey(event)">
    <div id="proj-suggestions"></div>
  </div>
  <button class="btn-sw" onclick="switchProj()">切换</button>
  <div class="spacer"></div>
  <span id="last-upd"></span>
  <div id="conn-pill"><div class="dot" id="dot"></div><span id="conn-txt">连接中</span></div>
  <a class="a-logout" href="/logout">退出</a>
</div>

<!-- Tab bar -->
<div id="tabbar">
  <div class="tab active" onclick="goTab('overview')" id="t-overview">概览</div>
  <div class="tab" onclick="goTab('recon')" id="t-recon">
    侦查 <span class="tab-badge" id="tb-recon">—</span>
  </div>
  <div class="tab" onclick="goTab('active')" id="t-active">
    进行中 <span class="tab-badge" id="tb-active">0</span>
  </div>
  <div class="tab" onclick="goTab('findings')" id="t-findings">
    Findings <span class="tab-badge" id="tb-findings">0</span>
  </div>
</div>

<!-- No-proj state -->
<div id="no-proj">
  <div class="np-icon">📂</div>
  <div>请在顶部输入项目路径后点击「切换」</div>
</div>

<!-- Pages -->
<div id="pages" style="display:none">

  <!-- ① 概览 -->
  <div class="page active" id="p-overview">
    <div class="page-inner">

      <!-- KPI 6格 -->
      <div class="kpi-strip col6" id="kpi-row"></div>

      <!-- Roles + Queues -->
      <div class="g2">
        <div class="card">
          <div class="hd">Pipeline Roles</div>
          <div class="bd" style="padding:9px 11px">
            <div class="roles">
              <div class="rc" id="chip-daemon"><div class="dot" id="d-dot"></div>
                <span class="rc-name">Daemon</span>
                <div style="text-align:right"><div class="rc-st" id="d-st"></div><div class="rc-meta" id="d-meta"></div></div>
              </div>
              <div class="rc" id="chip-coord"><div class="dot" id="c-dot"></div>
                <span class="rc-name">Coordinator</span>
                <div style="text-align:right"><div class="rc-st" id="c-st" style="color:var(--text3)">已退役</div></div>
              </div>
              <div class="rc" id="chip-disp"><div class="dot" id="p-dot"></div>
                <span class="rc-name">Dispatcher</span>
                <div style="text-align:right"><div class="rc-st" id="p-st"></div><div class="rc-meta" id="p-meta"></div></div>
              </div>
            </div>
          </div>
        </div>
        <div class="card">
          <div class="hd">Queues</div>
          <div class="bd" style="padding:8px 13px">
            <div class="qrow">
              <span class="q-name">Scout</span>
              <div class="qn">
                <span><span class="qnv" id="sq-p">0</span><span class="qnl"> 运行</span></span>
                <span><span class="qnv" id="sq-w">0</span><span class="qnl"> 等待</span></span>
                <span><span class="qnv" id="sq-d">0</span><span class="qnl"> 完成</span></span>
                <div class="qbar"><div class="qbf" id="sq-bar" style="width:0%"></div></div>
              </div>
              <span class="q-pct" id="sq-pct">0%</span>
            </div>
            <div class="qrow">
              <span class="q-name">Chase</span>
              <div class="qn">
                <span><span class="qnv" id="cq-p">0</span><span class="qnl"> 运行</span></span>
                <span><span class="qnv" id="cq-w">0</span><span class="qnl"> 等待</span></span>
                <span><span class="qnv" id="cq-d">0</span><span class="qnl"> 完成</span></span>
                <div class="qbar"><div class="qbf chase" id="cq-bar" style="width:0%"></div></div>
              </div>
              <span class="q-pct" id="cq-pct">0%</span>
            </div>
          </div>
        </div>
      </div>

      <!-- Findings summary + Seed progress -->
      <div class="g2">
        <div class="card al al-red">
          <div class="hd">Findings <span class="badge" id="ov-find-total">0</span></div>
          <div class="bd">
            <div class="sev-strip" id="ov-sev-strip"><div class="empty" style="padding:4px 0">暂无发现</div></div>
          </div>
        </div>
        <div class="card al al-green">
          <div class="hd">Seed Progress</div>
          <div class="bd">
            <div class="seed-bar-wrap" style="margin-top:0">
              <div class="bar-hd">
                <span class="lbl">维度完成率</span>
                <span class="pct" id="ov-dim-pct">0%</span>
              </div>
              <div class="bigbar"><div class="bigbar-fill" id="ov-dim-bar" style="width:0%"></div></div>
              <div class="bar-meta" id="ov-dim-meta">—</div>
            </div>
          </div>
        </div>
      </div>

      <!-- Recent Reports + Alerts -->
      <div class="g2">
        <div class="card al al-orange">
          <div class="hd">Recent Reports</div>
          <div class="bd" id="ov-reports" style="max-height:220px;overflow-y:auto"><div class="empty">暂无报告</div></div>
        </div>
        <div class="card al al-purple">
          <div class="hd">Daemon Alerts <span class="badge alert" id="ov-alert-cnt">0</span></div>
          <div class="bd" id="ov-alerts" style="max-height:220px;overflow-y:auto"><div class="empty">无告警</div></div>
        </div>
      </div>

      <!-- Daemon Log -->
      <div class="card">
        <div class="hd">Daemon Log <span class="badge">尾部 25 行</span></div>
        <div class="bd" style="padding:8px 10px"><div class="logbox" id="ov-dlog">—</div></div>
      </div>

    </div>
  </div><!-- /overview -->

  <!-- ② 侦查 -->
  <div class="page" id="p-recon">
    <div class="page-inner">

      <!-- Seeds 统计 3格 -->
      <div class="g3">
        <div class="card al al-blue">
          <div class="hd">Seeds 状态</div>
          <div class="bd" id="rc-status"><div class="empty">—</div></div>
        </div>
        <div class="card al al-purple">
          <div class="hd">Seeds 代际</div>
          <div class="bd" id="rc-gen"><div class="empty">—</div></div>
        </div>
        <div class="card al al-orange">
          <div class="hd">资产类型</div>
          <div class="bd" id="rc-type"><div class="empty">—</div></div>
        </div>
      </div>

      <!-- 全量 Seeds 表 -->
      <div class="card">
        <div class="hd" style="gap:10px;flex-wrap:wrap">
          全量 Seeds
          <span class="badge" id="rc-seed-cnt">0</span>
          <div style="display:flex;gap:6px;align-items:center;margin-left:auto;flex-wrap:wrap">
            <input id="rc-search" type="text" placeholder="搜索 seed…"
              style="background:var(--bg3);border:1px solid var(--border);border-radius:6px;
                     padding:4px 10px;color:var(--text);font-size:11px;outline:none;width:180px;font-family:var(--mono)"
              oninput="rcFilter()">
            <select id="rc-filter-type" onchange="rcFilter()"
              style="background:var(--bg3);border:1px solid var(--border);border-radius:6px;
                     padding:4px 8px;color:var(--text2);font-size:11px;outline:none">
              <option value="">全部类型</option>
            </select>
            <select id="rc-filter-gen" onchange="rcFilter()"
              style="background:var(--bg3);border:1px solid var(--border);border-radius:6px;
                     padding:4px 8px;color:var(--text2);font-size:11px;outline:none">
              <option value="">全部代际</option>
            </select>
            <select id="rc-filter-st" onchange="rcFilter()"
              style="background:var(--bg3);border:1px solid var(--border);border-radius:6px;
                     padding:4px 8px;color:var(--text2);font-size:11px;outline:none">
              <option value="">全部状态</option>
              <option value="done">done</option>
              <option value="pending">pending</option>
              <option value="running">running</option>
            </select>
          </div>
        </div>
        <div class="bd" style="padding:0;overflow-x:auto">
          <table id="rc-seed-table">
            <colgroup>
              <col style="width:34%"><col style="width:8%"><col style="width:6%">
              <col style="width:9%"><col style="width:28%"><col style="width:8%"><col style="width:7%">
            </colgroup>
            <thead><tr>
              <th onclick="rcSort('value')" class="sortable">Seed ↕</th>
              <th onclick="rcSort('type')"  class="sortable">类型 ↕</th>
              <th onclick="rcSort('gen')"   class="sortable">代际 ↕</th>
              <th onclick="rcSort('status')" class="sortable">状态 ↕</th>
              <th>维度覆盖</th>
              <th onclick="rcSort('added')" class="sortable">加入 ↕</th>
              <th>来源</th>
            </tr></thead>
            <tbody id="rc-seed-tbody"><tr><td colspan="7" class="empty">加载中…</td></tr></tbody>
          </table>
        </div>
        <div id="rc-seed-footer" style="display:flex;align-items:center;justify-content:space-between;
          padding:7px 14px;border-top:1px solid var(--border2);gap:10px;flex-wrap:wrap">
          <span style="font-size:11px;color:var(--text3)">
            第 <span id="rc-page-info">1</span> 页 &nbsp;·&nbsp;
            共 <span id="rc-visible">0</span> 条匹配 / <span id="rc-total">0</span> 条
          </span>
          <div style="display:flex;gap:4px;align-items:center">
            <button onclick="rcPage(-1)" id="rc-prev" class="pg-btn">‹ 上一页</button>
            <span id="rc-page-btns" style="display:flex;gap:3px"></span>
            <button onclick="rcPage(1)"  id="rc-next" class="pg-btn">下一页 ›</button>
            <select id="rc-page-size" onchange="rcFilter()"
              style="background:var(--bg3);border:1px solid var(--border);border-radius:6px;
                     padding:4px 7px;color:var(--text2);font-size:11px;outline:none;margin-left:6px">
              <option value="25">25 条/页</option>
              <option value="50" selected>50 条/页</option>
              <option value="100">100 条/页</option>
            </select>
          </div>
        </div>
      </div>

      <!-- Oplog -->
      <div class="card">
        <div class="hd">Oplog</div>
        <div class="bd" style="padding:8px 10px"><div class="logbox" id="rc-oplog">—</div></div>
      </div>

    </div>
  </div><!-- /recon -->

  <!-- ③ 进行中 -->
  <div class="page" id="p-active">
    <div class="page-inner">

      <div class="card">
        <div class="hd">Active Scouts <span class="badge" id="ac-sc-cnt">0</span>
          <span style="font-weight:400;text-transform:none;letter-spacing:0;color:var(--text3)">· 点击展开 prompt</span>
        </div>
        <div class="bd" style="padding:0;max-height:360px;overflow-y:auto" id="ac-scouts"><div class="empty">无活跃 Scout</div></div>
      </div>

      <div class="g2">
        <div class="card">
          <div class="hd">Active Attackers <span class="badge" id="ac-atk-cnt">0</span>
            <span style="font-weight:400;text-transform:none;letter-spacing:0;color:var(--text3)">· 点击展开 prompt</span>
          </div>
          <div class="bd" style="padding:0;max-height:340px;overflow-y:auto" id="ac-atks"><div class="empty">无活跃 Attacker</div></div>
        </div>
        <div class="card">
          <div class="hd">Chase Pending <span class="badge" id="ac-chp-cnt">0</span></div>
          <div class="bd" style="padding:0;max-height:340px;overflow-y:auto" id="ac-chp"><div class="empty">等待队列空</div></div>
        </div>
      </div>

    </div>
  </div><!-- /active -->

  <!-- ④ Findings -->
  <div class="page" id="p-findings">
    <div class="page-inner">

      <div class="card">
        <div class="hd">Findings Board <span class="badge" id="fi-cnt">0</span>
          <span style="font-weight:400;text-transform:none;letter-spacing:0;color:var(--text3)">· 点击行展开详情</span>
        </div>
        <div class="bd" style="padding:0" id="fi-board"><div class="empty">暂无发现</div></div>
      </div>

    </div>
  </div><!-- /findings -->

</div><!-- /pages -->

<!-- 通用全文弹层：报告全文 / 任务全文 -->
<div class="ov-mask" id="ov-mask" onclick="if(event.target===this)closeOv()">
  <div class="ov-box">
    <div class="ov-hd"><span class="t" id="ov-t">—</span>
      <button class="x" onclick="closeOv()">✕ 关闭</button></div>
    <div class="ov-bd" id="ov-bd"></div>
  </div>
</div>

<script>
'use strict';
let evtSrc=null, lastData=null, projList=[], curTab='overview';
let rcSeedData=[], rcSortKey='value', rcSortAsc=true;

let rcFiltered=[], rcCurPage=1;
function rcFilter(){
  const q=(document.getElementById('rc-search').value||'').toLowerCase();
  const ft=document.getElementById('rc-filter-type').value;
  const fg=document.getElementById('rc-filter-gen').value;
  const fs=document.getElementById('rc-filter-st').value;
  let rows=rcSeedData;
  if(q) rows=rows.filter(s=>s.value.toLowerCase().includes(q)||s.source.toLowerCase().includes(q));
  if(ft) rows=rows.filter(s=>s.type===ft);
  if(fg) rows=rows.filter(s=>s.gen===fg);
  if(fs) rows=rows.filter(s=>s.status===fs);
  rows=[...rows].sort((a,b)=>{
    let va=a[rcSortKey]||'', vb=b[rcSortKey]||'';
    if(rcSortKey==='dd') va=a.dd/Math.max(a.dt,1), vb=b.dd/Math.max(b.dt,1);
    if(typeof va==='number') return rcSortAsc?va-vb:vb-va;
    return rcSortAsc?String(va).localeCompare(String(vb)):String(vb).localeCompare(String(va));
  });
  rcFiltered=rows;
  rcCurPage=1;
  rcRenderPage();
}
function rcRenderPage(){
  const ps=parseInt(document.getElementById('rc-page-size').value)||50;
  const total=rcFiltered.length;
  const pages=Math.max(1,Math.ceil(total/ps));
  if(rcCurPage>pages) rcCurPage=pages;
  const start=(rcCurPage-1)*ps, end=Math.min(start+ps,total);
  const slice=rcFiltered.slice(start,end);
  const TC2={domain:'#4a9eff',ip:'#1ec876'};
  const GC2={G0:'#4a9eff',G1:'#1ec876',G2:'#e8a020',G3:'#ff6b2b'};
  const SC2={done:'#1ec876',pending:'#4a5f78',running:'#e8a020'};
  const tbody=document.getElementById('rc-seed-tbody');
  tbody.innerHTML=slice.length?slice.map(s=>{
    const tp=s.type,gp=s.gen,sp=s.status;
    const pct=s.dt?Math.round(s.dd/s.dt*100):0;
    const pcls=pct===100?'p100':pct>=75?'p75':pct>=50?'p50':pct>0?'p25':'p0';
    const tcol=TC2[tp]||'#4a5f78',gcol=GC2[gp]||'#4a5f78',scol=SC2[sp]||'#4a5f78';
    return `<tr>
      <td><span class="seed-val" title="${esc(s.value)}">${esc(s.value)}</span></td>
      <td><span style="display:inline-block;font-size:9.5px;font-weight:700;padding:1px 7px;border-radius:10px;
                       background:${tcol}22;color:${tcol};border:1px solid ${tcol}55">${esc(tp)}</span></td>
      <td><span style="display:inline-block;font-size:10px;font-weight:700;padding:1px 6px;border-radius:6px;font-family:var(--mono);
                       background:${gcol}22;color:${gcol}">${esc(gp)}</span></td>
      <td><span style="display:inline-block;font-size:9.5px;font-weight:700;padding:1px 7px;border-radius:10px;
                       background:${scol}22;color:${scol};border:1px solid ${scol}44">${esc(sp)}</span></td>
      <td><div class="dim-mini-wrap">
        <div class="dim-mini-bar"><div class="dim-mini-fill ${pcls}" style="width:${pct}%"></div></div>
        <span class="dim-mini-txt">${s.dd}/${s.dt} (${pct}%)</span>
      </div></td>
      <td><span class="date-txt">${esc(s.added)}</span></td>
      <td><span class="src-txt" title="${esc(s.source)}">${esc(s.source)}</span></td>
    </tr>`;
  }).join(''):'<tr><td colspan="7" class="empty">无匹配种子</td></tr>';
  // footer info
  document.getElementById('rc-visible').textContent=total;
  document.getElementById('rc-total').textContent=rcSeedData.length;
  document.getElementById('rc-page-info').textContent=rcCurPage+' / '+pages;
  document.getElementById('rc-prev').disabled=(rcCurPage<=1);
  document.getElementById('rc-next').disabled=(rcCurPage>=pages);
  // page number buttons (show at most 7)
  const btnBox=document.getElementById('rc-page-btns');
  let btns=[];
  const half=3;
  let lo=Math.max(1,rcCurPage-half), hi=Math.min(pages,rcCurPage+half);
  if(lo>1){btns.push(1); if(lo>2) btns.push('…');}
  for(let i=lo;i<=hi;i++) btns.push(i);
  if(hi<pages){if(hi<pages-1) btns.push('…'); btns.push(pages);}
  btnBox.innerHTML=btns.map(b=>b==='…'
    ?`<span style="color:var(--text3);font-size:11px;padding:0 2px">…</span>`
    :`<button class="pg-num${b===rcCurPage?' active':''}" onclick="rcGoPage(${b})">${b}</button>`
  ).join('');
  // sort indicators
  document.querySelectorAll('#rc-seed-table th.sortable').forEach(th=>{
    th.classList.remove('sort-asc','sort-desc');
    const m=th.getAttribute('onclick').match(/'([^']+)'/);
    if(m&&m[1]===rcSortKey) th.classList.add(rcSortAsc?'sort-asc':'sort-desc');
  });
}
function rcPage(delta){
  const ps=parseInt(document.getElementById('rc-page-size').value)||50;
  const pages=Math.max(1,Math.ceil(rcFiltered.length/ps));
  rcCurPage=Math.max(1,Math.min(pages,rcCurPage+delta));
  rcRenderPage();
}
function rcGoPage(n){rcCurPage=n;rcRenderPage();}
function rcSort(key){
  if(rcSortKey===key) rcSortAsc=!rcSortAsc;
  else{rcSortKey=key;rcSortAsc=true;}
  rcFilter();
}

// ── Tab routing ───────────────────────────────────────────────────────────────
function goTab(name){
  document.querySelectorAll('.tab').forEach(t=>t.classList.remove('active'));
  document.querySelectorAll('.page').forEach(p=>p.classList.remove('active'));
  document.getElementById('t-'+name).classList.add('active');
  document.getElementById('p-'+name).classList.add('active');
  curTab=name;
}

// ── SSE ───────────────────────────────────────────────────────────────────────
function connect(){
  if(evtSrc)evtSrc.close();
  evtSrc=new EventSource('/events');
  evtSrc.onopen=()=>{
    document.getElementById('dot').className='dot live';
    document.getElementById('conn-txt').textContent='实时';
  };
  evtSrc.onmessage=e=>{if(e.data!=='ping'){try{render(JSON.parse(e.data))}catch(_){}}};
  evtSrc.onerror=()=>{
    document.getElementById('dot').className='dot dead';
    document.getElementById('conn-txt').textContent='重连中';
    setTimeout(connect,4000);
  };
}

// ── Helpers ───────────────────────────────────────────────────────────────────
function esc(s){return String(s||'').replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;')}
function age(s){
  if(s==null)return'—';s=Math.round(s);
  if(s<60)return s+'s';
  if(s<3600)return Math.floor(s/60)+'m'+String(s%60).padStart(2,'0')+'s';
  return Math.floor(s/3600)+'h'+String(Math.floor((s%3600)/60)).padStart(2,'0')+'m';
}
function setV(id,v,zg){
  const el=document.getElementById(id);if(!el)return;
  const pv=el.dataset.v;
  if(String(v)!==pv){el.dataset.v=String(v);el.textContent=v;
    el.classList.remove('flash');void el.offsetWidth;el.classList.add('flash')}
  if(zg!==undefined){const n=parseFloat(v);el.classList.toggle('z',zg?(isNaN(n)||n===0):false)}
}
function fmtLog(l){
  let e=esc(l).trim().replace(/\s*\|\s*$/,'');let ts='';
  const m=e.match(/^(\[?(\d{4}-\d{2}-\d{2}[ T])?(\d{1,2}:\d{2}(?::\d{2})?)\]?)[\s]+/);
  if(m){ts=`<span class="lg-ts">${m[1]}</span>`;e=e.slice(m[0].length)}
  let body;
  if(/^#{1,6}\s/.test(e))body=`<span class="lg-h">${e.replace(/^#{1,6}\s*/,'')}</span>`;
  else if(/^[-*]\s/.test(e))body=`<span class="lg-li">└</span> ${e.replace(/^[-*]\s*/,'')}`;
  else body=e;
  let cls='';
  if(/ERROR|失败|死亡|超时|STALL|FATAL/i.test(body))cls='err';
  else if(/WARN|⚠|告警|RESPAWN/i.test(body))cls='warn';
  else if(/done|完成|成功|spawn|发现|registered/i.test(body))cls='ok';
  return `<div class="lg ${cls}">${ts}${body}</div>`;
}
function fmtAlert(a){
  const e=esc(a),isErr=a.includes('[ERROR]')||a.includes('RESPAWN');
  let tag='',body=e;
  const m=e.match(/^\[([A-Z][A-Z-]+)\]\s*/);
  if(m){tag=`<span class="al-tag ${isErr?'err':'warn'}">${m[1]}</span>`;body=e.slice(m[0].length)}
  return `<div class="al-item ${isErr?'err':'warn'}">${tag}<span class="al-body ${isErr?'err':'warn'}">${body}</span></div>`;
}

// ── Row expand (task 全字段 + prompt 全文) ─────────────────────────────────────
async function toggleTask(rowEl,qname,fname){
  const nx=rowEl.nextElementSibling;
  if(nx&&nx.classList.contains('detail-row')){nx.remove();return}
  document.querySelectorAll('tr.detail-row').forEach(r=>r.remove());
  const tr=document.createElement('tr');tr.className='detail-row';
  tr.innerHTML=`<td colspan="6"><div class="detail-box"><pre class="prompt-pre" style="color:var(--text3)">加载中…</pre></div></td>`;
  rowEl.after(tr);
  try{
    const r=await fetch(`/api/task?q=${encodeURIComponent(qname)}&f=${encodeURIComponent(fname)}`);
    const d=await r.json();
    const box=tr.querySelector('.detail-box');
    if(d.error){
      box.innerHTML=`<pre class="prompt-pre">⚠ ${esc(d.error)}${d.raw?'\n\n'+esc(d.raw):''}</pre>`;
      return;
    }
    const SKIP={prompt:1,raw:1,agent:1};
    const kv=Object.keys(d).filter(k=>!SKIP[k]).map(k=>{
      let v=d[k];
      if(v&&typeof v==='object')v=JSON.stringify(v,null,2);
      return esc(k)+'：'+esc(String(v));
    }).join('\n');
    const ag=d.agent;
    const agLine=ag?` · 活兵 ${esc(ag.agent_type)}#${esc(ag.agent_id)} · 空闲 ${ag.idle_s}s`:'';
    const plen=String(d.prompt||'').length;
    box.innerHTML=`<div style="font-size:10.5px;color:var(--text3);margin-bottom:6px">任务文件全文 ${esc(qname)}/${esc(fname)}${agLine}</div>`
      +`<pre class="prompt-pre" style="white-space:pre-wrap">${kv||'（空任务文件）'}</pre>`
      +`<div style="font-size:10.5px;color:var(--text3);margin:8px 0 4px">── ${ag?'活兵实际收到的任务全文':'prompt 全文'}（${plen} 字符）──</div>`
      +`<pre class="prompt-pre" style="white-space:pre-wrap;max-height:340px;overflow:auto">${esc(d.prompt||'（该任务暂无 prompt — 占位文件只有任务字段）')}</pre>`;
  }catch(ex){tr.querySelector('pre').textContent='⚠ '+ex}
}
function toggleFinding(rowEl,fid){
  const nx=rowEl.nextElementSibling;
  if(nx&&nx.classList.contains('detail-row')){nx.remove();return}
  document.querySelectorAll('tr.detail-row').forEach(r=>r.remove());
  const f=(lastData&&lastData.findings_list||[]).find(x=>x.id===fid);
  if(!f)return;
  const ref=(String(f.report||'').match(/r\d{2,4}/)||[])[0];
  const repBtn=ref?`<div style="margin-top:10px"><button style="background:linear-gradient(135deg,#1557d6,#4f9eff);border:none;border-radius:6px;padding:6px 14px;color:#fff;font-size:12px;cursor:pointer" onclick="event.stopPropagation();openReport(null,${esc(JSON.stringify(ref))})">📄 打开完整报告 ${esc(ref)}</button></div>`:'';
  const tr=document.createElement('tr');tr.className='detail-row';
  tr.innerHTML=`<td colspan="5"><div class="detail-box"><div class="detail-kv">`
    +`<b>Evidence</b>\n${esc(f.evidence||'—')}\n\n<b>Description</b>\n${esc(f.description||'—')}`
    +(f.assigned?`\n\n<b>Assigned</b> ${esc(f.assigned)}`:'')
    +(f.report?`\n\n<b>Report</b> ${esc(f.report)}`:'')
    +`</div>${repBtn}</div></td>`;
  rowEl.after(tr);
}

// ── 全文弹层：报告 / Markdown ─────────────────────────────────────────────────
function openOv(title,html){
  document.getElementById('ov-t').textContent=title;
  document.getElementById('ov-bd').innerHTML=html;
  document.getElementById('ov-mask').classList.add('on');
}
function closeOv(){document.getElementById('ov-mask').classList.remove('on')}
document.addEventListener('keydown',e=>{if(e.key==='Escape')closeOv()});
function mdHtml(src){
  const lines=String(src||'').split(/\r?\n/);
  const out=[];let inCode=false,buf=[];
  const inline=s=>s.replace(/\*\*([^*]+)\*\*/g,'<b>$1</b>')
                   .replace(/`([^`]+)`/g,'<code style="background:rgba(79,158,255,.12);padding:0 4px;border-radius:4px;color:#79b8ff">$1</code>');
  const flush=()=>{if(buf.length){out.push('<pre class="md">'+buf.join('\n')+'</pre>');buf=[]}};
  for(const raw of lines){
    const ln=esc(raw);
    if(/^\s*```/.test(ln)){
      if(inCode){flush();inCode=false}else{flush();inCode=true}
      continue;
    }
    if(inCode){buf.push(ln);continue}
    let m;
    if(m=ln.match(/^(#{1,4})\s+(.*)$/)){
      const h=m[1].length;
      out.push(`<div style="margin:${h<3?'16px':'12px'} 0 6px;font-weight:700;color:${h<3?'var(--text)':'var(--blue)'};font-size:${h<2?'17px':h===2?'15px':'13.5px'}">${inline(m[2])}</div>`);
    }
    else if(/^\s*([-*]|\d+\.)\s+/.test(ln))
      out.push(`<div style="margin-left:16px">${ln.replace(/^(\s*)[-*]\s+/,'$1• ')}</div>`);
    else if(/^\s*\|.*\|\s*$/.test(ln))
      out.push(`<div style="font-family:var(--mono);font-size:11px">${ln}</div>`);
    else if(!ln.trim())
      out.push('<div style="height:8px"></div>');
    else
      out.push(`<div>${inline(ln)}</div>`);
  }
  if(inCode)flush();
  return out.join('');
}
async function openReport(path,ref){
  openOv('加载中…','<pre class="md">正在拉取报告全文…</pre>');
  try{
    const u=path?`/api/report?path=${encodeURIComponent(path)}`:`/api/report?ref=${encodeURIComponent(ref)}`;
    const r=await fetch(u);const d=await r.json();
    if(d.error){openOv('报告',`<pre class="md">⚠ ${esc(d.error)}</pre>`);return}
    openOv(d.title||String(ref||path),
      `<div class="meta">${esc(d.path||('ref='+ref))} · ${d.content.length} 字符 · 完整全文</div>`+mdHtml(d.content));
  }catch(ex){openOv('报告',`<pre class="md">⚠ ${esc(String(ex))}</pre>`)}
}

// ── Render ────────────────────────────────────────────────────────────────────
function render(d){
  if(!d||!d.daemon)return;
  lastData=d;
  document.getElementById('no-proj').style.display='none';
  document.getElementById('pages').style.display='block';
  const pi=document.getElementById('proj-input');if(!pi.value)pi.value=d.sdir||'';
  const dt=new Date(d.ts*1000);
  document.getElementById('last-upd').textContent=dt.toLocaleTimeString('zh-CN',{hour12:false});

  const sq=d.queues.scout,cq=d.queues.chase,sd=d.seeds,cnt=d.findings.counts||{};
  const scProc=sq.processing||0,scPend=sq.pending||0,scDone=sq.done||0;
  const atkProc=cq.processing||0,atkPend=cq.pending||0,atkDone=cq.done||0;
  const rp=d.reports||{};
  const rpTotal=(rp.CRITICAL||0)+(rp.HIGH||0)+(rp.MEDIUM||0)+(rp.LOW||0)+(rp.INFO||0);
  const scouts=d.active_scouts||[],atks=d.active_attackers||[];

  // ── Tab badges ──
  document.getElementById('tb-recon').textContent=sd.total?sd.total+'种子':'—';
  const actCnt=scouts.length+atks.length;
  document.getElementById('tb-active').textContent=actCnt;
  document.getElementById('tb-active').className='tab-badge'+(actCnt>0?' alert':'');
  const fCnt=d.findings.total;
  document.getElementById('tb-findings').textContent=fCnt;
  document.getElementById('tb-findings').className='tab-badge'+((cnt.CRITICAL||cnt.HIGH)?(' alert'):'');

  // ── KPI ──
  const sqTotal=scProc+scPend+scDone,cqTotal=atkProc+atkPend+atkDone;
  const dimPct=sd.total_dims>0?Math.round(sd.done_dims/sd.total_dims*100):0;
  const crit=cnt.CRITICAL||0,high=cnt.HIGH||0;
  const kpis=[
    {lbl:'Seeds',val:sd.done+'/'+sd.total,sub:'总种子 '+sd.total,c:''},
    {lbl:'维度完成',val:dimPct+'%',sub:sd.done_dims+'/'+sd.total_dims+' dims',c:dimPct===100?'c-green':''},
    {lbl:'Scouts',val:scProc,sub:'累计完成 '+scDone,c:scProc>0?'c-green':''},
    {lbl:'Attackers',val:atkProc,sub:'累计完成 '+atkDone,c:atkProc>0?'c-green':''},
    {lbl:'Findings',val:fCnt,sub:crit>0?'CRIT '+crit+' · HIGH '+high:(high>0?'HIGH '+high:'—'),
     c:crit>0?'c-red':high>0?'c-orange':''},
    {lbl:'Reports',val:rpTotal,sub:'C '+( rp.CRITICAL||0)+' · H '+(rp.HIGH||0),c:rpTotal>0?'c-blue':''},
  ];
  const kpiRow=document.getElementById('kpi-row');
  kpiRow.className='kpi-strip col6';
  kpiRow.innerHTML=kpis.map(k=>`<div class="kpi ${k.c}">
    <div class="k-lbl">${k.lbl}</div>
    <div class="k-val${!k.val||k.val==='0'||k.val==='0%'?' z':''}">${esc(String(k.val))}</div>
    <div class="k-sub">${esc(k.sub)}</div></div>`).join('');

  // ── Roles ──
  function chip(chipId,dotId,stId,metaId,alive,stText,metaText,stColor){
    const ch=document.getElementById(chipId);
    document.getElementById(dotId).className='dot'+(alive?' live':' dead');
    const st=document.getElementById(stId);st.textContent=stText;
    st.style.color=stColor||(alive?'var(--green)':'var(--red)');
    if(metaId)document.getElementById(metaId).textContent=metaText||'';
    ch.classList.toggle('dead',!alive);
  }
  const dm=d.daemon;
  chip('chip-daemon','d-dot','d-st','d-meta',dm.alive,dm.alive?'存活':'离线',
    (dm.hb_age!=null?'hb '+age(dm.hb_age):'无心跳')+(dm.pid?' · pid '+dm.pid:''));
  document.getElementById('chip-coord').classList.remove('dead');
  document.getElementById('c-dot').className='dot';
  chip('chip-disp','p-dot','p-st','p-meta',d.dispatcher.alive,d.dispatcher.alive?'存活':'离线',
    (d.dispatcher.round!=null?'round '+d.dispatcher.round+' · ':'')+
    (d.dispatcher.age!=null?age(d.dispatcher.age):'未启动'));

  // ── Queues ──
  setV('sq-p',scProc);setV('sq-w',scPend);setV('sq-d',scDone);
  setV('cq-p',atkProc);setV('cq-w',atkPend);setV('cq-d',atkDone);
  const sqPct=sqTotal?Math.round(scDone/sqTotal*100):0,cqPct=cqTotal?Math.round(atkDone/cqTotal*100):0;
  document.getElementById('sq-bar').style.width=sqPct+'%';
  document.getElementById('cq-bar').style.width=cqPct+'%';
  document.getElementById('sq-pct').textContent=sqPct+'%';
  document.getElementById('cq-pct').textContent=cqPct+'%';

  // ── Overview: Findings + Seed ──
  setV('ov-find-total',fCnt);
  const SEV=['CRITICAL','HIGH','MEDIUM','LOW','INFO','CEILING'];
  document.getElementById('ov-sev-strip').innerHTML=
    SEV.filter(s=>cnt[s]>0).map(s=>`<span class="sbig ${s}">${s} ${cnt[s]}</span>`).join('')||
    '<div class="empty" style="padding:4px 0">暂无发现</div>';
  document.getElementById('ov-dim-pct').textContent=dimPct+'%';
  document.getElementById('ov-dim-bar').style.width=dimPct+'%';
  document.getElementById('ov-dim-meta').textContent=`${sd.done}/${sd.total} seeds · ${sd.done_dims}/${sd.total_dims} dims`;

  // ── Overview: Reports ──
  const rpts=d.recent_reports||[];
  document.getElementById('ov-reports').innerHTML=rpts.length?
    rpts.map(r=>`<div class="rpt-row" title="点击查看完整报告全文" onclick="openReport(${esc(JSON.stringify(r.path||''))},null)"><span class="sev ${r.sev}">${r.sev}</span>
      <span class="rpt-name" title="${esc(r.name)}">${esc(r.name)}</span>
      <span class="rpt-title" title="${esc(r.title)}">${esc(r.title)}</span>
      <span class="rpt-age">${age(r.age_s)}</span></div>`).join(''):
    '<div class="empty">暂无报告</div>';

  // ── Overview: Alerts ──
  const alerts=d.alerts||[];
  setV('ov-alert-cnt',alerts.length);
  document.getElementById('ov-alerts').innerHTML=alerts.length?alerts.map(fmtAlert).join(''):'<div class="empty">无告警</div>';

  // ── Overview: Daemon log ──
  const dtail=d.daemon_tail||[];
  const dl=document.getElementById('ov-dlog');
  dl.innerHTML=dtail.length?dtail.map(fmtLog).join(''):'<span style="color:var(--text3)">—</span>';
  dl.scrollTop=dl.scrollHeight;

  // ── Recon: stat bars ──
  const ST_COL={done:'#1ec876',pending:'#4a9eff',running:'#e8a020',failed:'#ff3b5c',skipped:'#4a5f78'};
  const GEN_COL={G0:'#4a9eff',G1:'#1ec876',G2:'#e8a020',G3:'#ff6b2b'};
  const TC={domain:'#4a9eff',ip:'#1ec876',api_endpoint:'#e8a020',port_service:'#ff6b2b',
            framework:'#9d7aff',code_repo:'#ff6b9d',credential:'#ff3b5c',unknown:'#4a5f78'};
  function mkBars(el,entries,cols,total){
    el.innerHTML=entries.length?entries.map(([k,v])=>{
      const p=Math.round(v/Math.max(total,1)*100),col=cols[k]||'#4a5f78';
      return `<div class="stat-row"><span class="stat-nm">${esc(k)}</span>
        <div class="stat-bar"><div class="stat-fill" style="width:${p}%;background:${col}"></div></div>
        <span class="stat-n">${v}</span></div>`;
    }).join(''):'<div class="empty">—</div>';
  }
  const bySt=d.seeds_by_status||{},byGen=d.seeds_by_gen||{},byType=d.seeds_by_type||{};
  const tot=Math.max(d.seeds.total,1);
  mkBars(document.getElementById('rc-status'),Object.entries(bySt).sort((a,b)=>b[1]-a[1]),ST_COL,tot);
  mkBars(document.getElementById('rc-gen'),Object.entries(byGen).sort((a,b)=>a[0]>b[0]?1:-1),GEN_COL,tot);
  mkBars(document.getElementById('rc-type'),Object.entries(byType).sort((a,b)=>b[1]-a[1]),TC,tot);

  // ── Recon: 全量 Seeds 表 ──
  rcSeedData = d.seeds_list || [];
  document.getElementById('rc-seed-cnt').textContent = rcSeedData.length;
  document.getElementById('rc-total').textContent = rcSeedData.length;
  // 填充类型 / 代际 filter 选项（首次加载时）
  const typeSet=new Set(rcSeedData.map(s=>s.type));
  const genSet =new Set(rcSeedData.map(s=>s.gen));
  const tSel=document.getElementById('rc-filter-type');
  const gSel=document.getElementById('rc-filter-gen');
  const prevT=tSel.value, prevG=gSel.value;
  if(tSel.options.length<=1){
    [...typeSet].sort().forEach(t=>{const o=document.createElement('option');o.value=t;o.textContent=t;tSel.appendChild(o);});
  }
  if(gSel.options.length<=1){
    [...genSet].sort().forEach(g=>{const o=document.createElement('option');o.value=g;o.textContent=g;gSel.appendChild(o);});
  }
  tSel.value=prevT; gSel.value=prevG;
  rcFilter();

  // ── Recon: Oplog ──
  const oplog=d.oplog||[];
  const ol=document.getElementById('rc-oplog');
  ol.innerHTML=oplog.length?oplog.map(fmtLog).join(''):'<span style="color:var(--text3)">—</span>';
  ol.scrollTop=ol.scrollHeight;

  // ── Active: Scouts ──
  setV('ac-sc-cnt',scouts.length);
  const scBody=document.getElementById('ac-scouts');
  scBody.innerHTML=scouts.length?`<table><thead><tr>
    <th style="width:35%">Seed</th><th style="width:28%">Dimension</th>
    <th style="width:7%">Gen</th><th style="width:12%">Age</th><th style="width:18%">Source</th>
  </tr></thead><tbody>${scouts.map(s=>`
    <tr class="rowclick" onclick="toggleTask(this,'scout_queue','${esc(s.file)}')">
    <td class="m" title="${esc(s.seed)}">${esc(s.seed)}</td>
    <td title="${esc(s.dimension)}">${esc(s.dimension)}</td>
    <td class="dim">${esc(s.generation)}</td>
    <td class="age">${age(s.age_s)}</td>
    <td class="dim">${esc(s.source)}</td></tr>`).join('')}</tbody></table>`:
    '<div class="empty">无活跃 Scout</div>';

  // ── Active: Attackers ──
  setV('ac-atk-cnt',atks.length);
  const atkBody=document.getElementById('ac-atks');
  atkBody.innerHTML=atks.length?`<table><thead><tr>
    <th style="width:32%">Target</th><th style="width:34%">Type / Title</th>
    <th style="width:12%">Age</th><th style="width:22%">Sev/FID</th>
  </tr></thead><tbody>${atks.map(a=>`
    <tr class="rowclick" onclick="toggleTask(this,'chase_queue','${esc(a.file)}')">
    <td class="m" title="${esc(a.seed)}">${esc(a.seed)}</td>
    <td title="${esc(a.title||a.dimension)}"><span class="dim">${esc(a.dimension)}</span>${a.title?' · '+esc(a.title):''}</td>
    <td class="age">${age(a.age_s)}</td>
    <td class="dim">${esc(a.generation||'-')}${a.fid?' · '+esc(a.fid):''}</td></tr>`).join('')}</tbody></table>`:
    '<div class="empty">无活跃 Attacker</div>';

  // ── Active: Chase Pending ──
  const chp=d.chase_pending||[];
  setV('ac-chp-cnt',chp.length);
  const chpBody=document.getElementById('ac-chp');
  chpBody.innerHTML=chp.length?`<table><thead><tr>
    <th style="width:14%">Sev</th><th style="width:20%">FID/Type</th>
    <th style="width:38%">Target / Title</th><th style="width:12%">Age</th>
  </tr></thead><tbody>${chp.map(c=>`
    <tr class="rowclick" onclick="toggleTask(this,'chase_queue',${esc(JSON.stringify(c.file||''))})">
    <td><span class="sev ${c.sev}">${esc(c.sev)}</span></td>
    <td class="m">${esc(c.fid||'-')} <span class="dim">${esc(c.type)}</span></td>
    <td class="m" title="${esc(c.title)}">${esc(c.target)}<span class="dim"> · ${esc(c.title)}</span></td>
    <td class="age">${age(c.age_s)}</td></tr>`).join('')}</tbody></table>`:
    '<div class="empty">等待队列空</div>';

  // ── Findings Board ──
  const fls=d.findings_list||[];
  setV('fi-cnt',fls.length);
  const fiBody=document.getElementById('fi-board');
  fiBody.innerHTML=fls.length?`<table><thead><tr>
    <th style="width:10%">Sev</th><th style="width:8%">FID</th>
    <th style="width:22%">Target</th><th style="width:44%">Title</th><th style="width:16%">Report/Status</th>
  </tr></thead><tbody>${fls.map(f=>`
    <tr class="rowclick" onclick="toggleFinding(this,'${esc(f.id)}')">
    <td><span class="sev ${f.sev}">${esc(f.sev)}</span></td>
    <td class="m">${esc(f.id)}</td>
    <td class="m" title="${esc(f.target)}">${esc(f.target)}</td>
    <td title="${esc(f.title)}">${esc(f.title)}</td>
    <td><span class="st ${esc(f.status)}">${esc(f.status)}</span>${f.report?' <span class="dim">'+esc(f.report)+'</span>':''}</td>
    </tr>`).join('')}</tbody></table>`:
    '<div class="empty">暂无发现</div>';
}

// ── Project selector ──────────────────────────────────────────────────────────
async function loadProjs(){
  try{const r=await fetch('/api/projects');projList=await r.json()}catch(_){}
}
function onInp(){
  const v=document.getElementById('proj-input').value.trim();
  const box=document.getElementById('proj-suggestions');
  if(!v){box.style.display='none';return}
  const m=projList.filter(p=>p.toLowerCase().includes(v.toLowerCase()));
  if(!m.length){box.style.display='none';return}
  box.innerHTML=m.map(p=>`<div class="sug-item" onclick="selProj('${esc(p)}')">${esc(p)}</div>`).join('');
  box.style.display='block';
}
function onKey(e){if(e.key==='Enter')switchProj();if(e.key==='Escape')document.getElementById('proj-suggestions').style.display='none'}
function selProj(p){document.getElementById('proj-input').value=p;document.getElementById('proj-suggestions').style.display='none';switchProj()}
async function switchProj(){
  const v=document.getElementById('proj-input').value.trim();if(!v)return;
  document.getElementById('proj-suggestions').style.display='none';
  try{
    const r=await fetch('/api/sdir',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({sdir:v})});
    const j=await r.json();if(!j.ok)alert(j.error||'设置失败');
  }catch(e){alert('切换失败: '+e)}
}

// ── Init ──────────────────────────────────────────────────────────────────────
document.addEventListener('DOMContentLoaded',()=>{
  loadProjs();connect();
  document.addEventListener('click',e=>{
    if(!e.target.closest('.proj-wrap'))document.getElementById('proj-suggestions').style.display='none';
  });
});
</script>
</body></body></html>"""

# ── HTTP Handler ──────────────────────────────────────────────────────────────
class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass  # 静默日志

    def send_json(self, data, code=200):
        body = json.dumps(data, ensure_ascii=False).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", len(body))
        self.end_headers()
        self.wfile.write(body)

    def send_html(self, html: str, code=200):
        body = html.encode()
        self.send_response(code)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", len(body))
        self.end_headers()
        self.wfile.write(body)

    def redirect(self, url: str):
        self.send_response(302)
        self.send_header("Location", url)
        self.end_headers()

    def _get_sdir(self) -> Path | None:
        with _sdir_lock:
            return _active_sdir

    def _serve_spa(self, path: str) -> None:
        """托管新版 SPA 静态资源；未知路径回退 index.html（history 路由）。"""
        rel = path.lstrip("/") or "index.html"
        f = (DIST / rel).resolve()
        try:
            f.relative_to(DIST.resolve())
        except ValueError:
            f = DIST / "index.html"
        if not f.is_file():
            f = DIST / "index.html"
        ctype = mimetypes.guess_type(str(f))[0] or "application/octet-stream"
        if ctype.startswith("text/") or ctype in ("application/javascript", "application/json"):
            ctype += "; charset=utf-8"
        data = f.read_bytes()
        self.send_response(200)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-cache" if f.name == "index.html" else "public, max-age=3600")
        self.end_headers()
        self.wfile.write(data)

    # GET
    def do_GET(self):
        parsed = urlparse(self.path)
        path = parsed.path

        if path == "/logout":
            self.send_response(302)
            self.send_header("Set-Cookie", "xjw=; Max-Age=0; Path=/")
            self.send_header("Location", "/login")
            self.end_headers()
            return

        # ── API / SSE：未登录返回 401 JSON（新 SPA 依赖，不再 302 到 HTML） ──
        if path.startswith("/api") or path == "/events":
            if not get_session(self):
                self.send_json({"error": "unauthorized"}, 401)
                return
        else:
            # ── 新版 SPA（dist 存在时）：静态资源与客户端路由 ──
            if DIST.is_dir():
                # 2026-10-08 用户指定回退：/ 与 /login 都走经典单文件面板（与 dash.vvvvpn.com 旧版一致），SPA 留在 /spa
                if path in ("/", "/login", "/legacy"):
                    if path == "/login":
                        self.send_html(LOGIN_HTML)
                        return
                    if not get_session(self):
                        self.redirect("/login")
                        return
                    self.send_html(DASHBOARD_HTML)
                    return
                if path != "/spa":
                    self._serve_spa(path)
                    return
                if not get_session(self):
                    self.redirect("/login")
                    return
                self._serve_spa("index.html")
                return

            # ── 旧版单文件面板回退（dist 不存在） ──
            if path == "/login":
                self.send_html(LOGIN_HTML)
                return
            if not get_session(self):
                self.redirect("/login")
                return
            if path == "/":
                self.send_html(DASHBOARD_HTML)
                return
            self.send_response(404)
            self.end_headers()
            return

        if path == "/api/projects":
            cfg = load_cfg()
            out = list(cfg.get("recent", []))
            for p in discover_projects():
                if p not in out:
                    out.append(p)
            self.send_json(out)
            return

        if path == "/api/data":
            sdir = self._get_sdir()
            if not sdir:
                self.send_json({"error": "no sdir"}, 400)
                return
            try:
                self.send_json(collect(sdir))
            except Exception as e:
                self.send_json({"error": str(e)}, 500)
            return

        # 【改40】任务文件全文（prompt 展开）：q=scout_queue|chase_queue & f=文件名
        if path == "/api/task":
            sdir = self._get_sdir()
            if not sdir:
                self.send_json({"error": "no sdir"}, 400)
                return
            qs = parse_qs(parsed.query)
            qname = qs.get("q", [""])[0]
            fname = qs.get("f", [""])[0]
            if qname not in ("scout_queue", "chase_queue") \
                    or "/" in fname or ".." in fname or not fname.endswith(".queue.json"):
                self.send_json({"error": "bad request"}, 400)
                return
            for sub in ("processing", "pending", "done"):
                tf = sdir / "pipeline" / qname / sub / fname
                if tf.exists():
                    d = _lj(tf)
                    if d:
                        # 占位文件一般没有 prompt —— 拼上活兵实际收到的任务全文
                        brief = _live_agent_brief(sdir, tf)
                        if brief:
                            p = brief.pop("prompt")
                            d["agent"] = brief
                            if not d.get("prompt"):
                                d["prompt"] = p
                        self.send_json(d)
                    else:
                        self.send_json({"error": "parse failed",
                                        "raw": tf.read_text(errors="replace")[:4000]})
                    return
            self.send_json({"error": "not found"}, 404)
            return

        # 【改41】漏洞报告全文：path=SEV/xxx.md 或 ref=rXXX（findings 的 r0XX_ref）
        if path == "/api/report":
            sdir = self._get_sdir()
            if not sdir:
                self.send_json({"error": "no sdir"}, 400)
                return
            rdir = (sdir / "reports").resolve()
            qs = parse_qs(parsed.query)
            rpath = qs.get("path", [""])[0]
            rref = qs.get("ref", [""])[0]
            target = None
            if rpath:
                if ".." in rpath or not rpath.endswith(".md") or rpath.startswith("/"):
                    self.send_json({"error": "bad request"}, 400)
                    return
                cand = (rdir / rpath).resolve()
                if not cand.is_relative_to(rdir) or not cand.is_file():
                    self.send_json({"error": "not found"}, 404)
                    return
                target = cand
            elif rref:
                if not re.fullmatch(r"r\d{2,4}", rref):
                    self.send_json({"error": "bad request"}, 400)
                    return
                hits = sorted(
                    (f for f in rdir.rglob("*.md")
                     if f.stem == rref or f.stem.startswith(rref + "-")),
                    key=lambda f: f.stem == rref, reverse=True)
                if not hits:
                    self.send_json({"error": "not found"}, 404)
                    return
                target = hits[0]
            else:
                self.send_json({"error": "bad request"}, 400)
                return
            try:
                content = target.read_text(errors="replace")
            except Exception as e:
                self.send_json({"error": str(e)}, 500)
                return
            if len(content) > 512 * 1024:
                content = content[:512 * 1024]
            title = content.splitlines()[0].strip("# ").strip() if content else target.name
            self.send_json({
                "path": target.relative_to(rdir).as_posix(),
                "title": title[:200],
                "content": content,
            })
            return

        if path == "/events":
            sdir = self._get_sdir()
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("X-Accel-Buffering", "no")
            self.end_headers()

            if not sdir:
                try:
                    self.wfile.write(b"data: {}\n\n")
                    self.wfile.flush()
                except Exception:
                    pass
                return

            q = BCAST.subscribe()
            try:
                # 立即推送当前快照
                try:
                    snap = json.dumps(collect(sdir), ensure_ascii=False)
                    self.wfile.write(f"data: {snap}\n\n".encode())
                    self.wfile.flush()
                except Exception:
                    pass

                while True:
                    try:
                        payload = q.get(timeout=25)
                        self.wfile.write(f"data: {payload}\n\n".encode())
                        self.wfile.flush()
                    except queue.Empty:
                        # heartbeat
                        self.wfile.write(b"data: ping\n\n")
                        self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError):
                pass
            finally:
                BCAST.unsubscribe(q)
            return

        self.send_response(404)
        self.end_headers()

    # POST
    def do_POST(self):
        parsed = urlparse(self.path)
        path = parsed.path
        length = int(self.headers.get("Content-Length", 0))
        body = self.rfile.read(length) if length else b""

        if path == "/login":
            cfg = load_cfg()
            params = parse_qs(body.decode(errors="replace"))
            username = params.get("username", [""])[0].strip()
            password = params.get("password", [""])[0]
            stored   = cfg.get("password_hash", "")
            if username == cfg.get("username", "") and stored and verify_pw(password, stored):
                token = new_session(username)
                self.send_response(302)
                self.send_header("Set-Cookie", f"xjw={token}; Path=/; HttpOnly; SameSite=Strict; Max-Age={SESSION_TTL}")
                self.send_header("Location", "/")
                self.end_headers()
            else:
                self.redirect("/login?err=1")
            return

        # ── 新版 SPA 登录（JSON）：成功后 Set-Cookie，与旧表单登录共用会话 ──
        if path == "/api/login":
            cfg = load_cfg()
            try:
                data = json.loads(body.decode(errors="replace") or "{}")
            except Exception:
                data = {}
            username = str(data.get("username", "")).strip()
            password = str(data.get("password", ""))
            stored = cfg.get("password_hash", "")
            if username == cfg.get("username", "") and stored and verify_pw(password, stored):
                token = new_session(username)
                out = json.dumps({"ok": True, "user": username}).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(out)))
                self.send_header("Set-Cookie",
                                 f"xjw={token}; Path=/; HttpOnly; SameSite=Strict; Max-Age={SESSION_TTL}")
                self.end_headers()
                self.wfile.write(out)
            else:
                self.send_json({"ok": False, "error": "Invalid username or password"}, 401)
            return

        sess = get_session(self)
        if not sess:
            self.send_json({"error": "unauthorized"}, 401)
            return

        if path == "/api/sdir":
            global _active_sdir
            try:
                data = json.loads(body)
                sdir = Path(data.get("sdir", "").strip()).resolve()
                if not sdir.exists():
                    self.send_json({"ok": False, "error": f"路径不存在: {sdir}"})
                    return
                with _sdir_lock:
                    _active_sdir = sdir
                # 保存到配置
                cfg = load_cfg()
                cfg["last_sdir"] = str(sdir)
                recent = cfg.get("recent", [])
                if str(sdir) not in recent:
                    recent.insert(0, str(sdir))
                    cfg["recent"] = recent[:10]
                save_cfg(cfg)
                # 更新 watcher
                WATCHER.set_sdir(sdir)
                self.send_json({"ok": True, "sdir": str(sdir)})
            except Exception as e:
                self.send_json({"ok": False, "error": str(e)})
            return

        self.send_response(404)
        self.end_headers()

# ── 初始化配置 ────────────────────────────────────────────────────────────────
def init_config():
    global _active_sdir
    cfg = load_cfg()
    if not cfg.get("username"):
        print("首次运行，创建配置文件…")
        username = input("管理员用户名 [admin]: ").strip() or "admin"
        import getpass
        password = getpass.getpass("管理员密码: ")
        if not password:
            print("密码不能为空")
            sys.exit(1)
        cfg = {
            "username": username,
            "password_hash": hash_pw(password),
            "last_sdir": "",
            "recent": [],
        }
        save_cfg(cfg)
        print(f"配置已保存到 {CONFIG_PATH}")

    # 恢复上次的 sdir
    last = cfg.get("last_sdir", "")
    if last and Path(last).exists():
        _active_sdir = Path(last).resolve()
        print(f"恢复上次项目: {_active_sdir}")

# ── Main ──────────────────────────────────────────────────────────────────────
def main():
    import argparse
    parser = argparse.ArgumentParser(description="XJ Watch Web 面板")
    parser.add_argument("--port", type=int, default=DEFAULT_PORT)
    parser.add_argument("--bind", default=DEFAULT_BIND)
    args = parser.parse_args()

    init_config()

    # 单实例锁（2026-09-05 yb16 事故根因）：双实例并存 = 陈旧内存态 config 覆盖源
    lock_file = open("/opt/systems/xj-watch-web/web.lock", "a+")
    try:
        fcntl.flock(lock_file, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except OSError:
        print("ERROR: another xj_watch_web instance already running — refusing to start",
              file=sys.stderr)
        sys.exit(1)

    # 启动 inotify watcher 线程
    WATCHER.start()
    if _active_sdir:
        WATCHER.set_sdir(_active_sdir)

    ThreadingHTTPServer.allow_reuse_address = True
    server = ThreadingHTTPServer((args.bind, args.port), Handler)
    print(f"XJ Watch Web 已启动: http://{args.bind}:{args.port}")
    if _active_sdir:
        print(f"当前项目: {_active_sdir}")
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\n停止")

if __name__ == "__main__":
    main()
