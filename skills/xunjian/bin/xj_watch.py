#!/usr/bin/env python3
"""
xj_watch.py — xunjian 实时监控面板 v2
用法: python3 xj_watch.py --sdir /root/deep/yb8 [--width 110]
文件变化时立即重绘（inotify 驱动），无轮询延迟。
"""

import os, sys, json, time, re, signal, argparse, select, struct, ctypes, ctypes.util
from datetime import datetime
from pathlib import Path

# ── 颜色 ─────────────────────────────────────────────────────────────────────
R   = "\033[31m";  G   = "\033[32m";  Y   = "\033[33m";  B   = "\033[34m"
M   = "\033[35m";  C   = "\033[36m";  W   = "\033[97m";  DIM = "\033[2m"
BLD = "\033[1m";   RST = "\033[0m";   UL  = "\033[4m"
BG_R= "\033[41m";  BG_Y= "\033[43m";  BG_G= "\033[42m"

def clr(text, *codes):
    return "".join(codes) + str(text) + RST

def strip_ansi(s):
    return re.sub(r'\033\[[0-9;]*m', '', s)

def vis_len(s):
    return len(strip_ansi(s))

def rpad(s, width):
    """右填充到视觉宽度 width（处理 ANSI 码）"""
    return s + " " * max(0, width - vis_len(s))

# ── 工具函数 ──────────────────────────────────────────────────────────────────
def age_str(ts: float) -> str:
    s = int(time.time() - ts)
    if s < 0:    return "0s"
    if s < 60:   return f"{s}s"
    if s < 3600: return f"{s//60}m{s%60:02d}s"
    return f"{s//3600}h{(s%3600)//60}m"

def age_color(ts: float):
    s = time.time() - ts
    if s < 60:   return G + BLD
    if s < 300:  return G
    if s < 900:  return Y
    return R + BLD

def parse_ts(val) -> float:
    if isinstance(val, (int, float)):
        return float(val)
    if isinstance(val, str):
        try:
            from datetime import timezone
            return datetime.fromisoformat(val.replace("Z", "+00:00")).timestamp()
        except Exception:
            pass
    return 0.0

def progbar(done, total, width=30) -> str:
    if total <= 0:
        pct = 0.0
        filled = 0
    else:
        pct = done / total
        filled = int(pct * width)
    bar = "█" * filled + "░" * (width - filled)
    pct_str = f"{pct*100:.1f}%"
    return f"[{bar}] {done}/{total} ({pct_str})"

def sev_color(sev: str):
    return {
        "CRITICAL": R + BLD,
        "HIGH":     Y + BLD,
        "MEDIUM":   C,
        "LOW":      DIM,
        "INFO":     DIM,
    }.get(sev.upper(), W)

def sev_icon(sev: str) -> str:
    return {"CRITICAL": "●", "HIGH": "●", "MEDIUM": "●", "LOW": "○", "INFO": "○"}.get(sev.upper(), "?")

# ── 数据读取 ──────────────────────────────────────────────────────────────────
def load_json(path: Path):
    try:
        return json.loads(path.read_text(errors="replace"))
    except Exception:
        return None

def daemon_info(sdir: Path) -> dict:
    pid_file = sdir / "daemon.pid"
    hb_file  = sdir / "daemon_heartbeat"
    result = {"alive": False, "pid": None, "hb_age": None}
    try:
        pid = int(pid_file.read_text().strip())
        result["pid"] = pid
        try:
            os.kill(pid, 0)
            result["alive"] = True
        except OSError:
            pass
        if hb_file.exists():
            result["hb_age"] = time.time() - hb_file.stat().st_mtime
    except Exception:
        pass
    return result

def role_info(pipeline: Path, role: str) -> dict:
    hb_path = pipeline / f".{role}_heartbeat.json"
    if not hb_path.exists():
        return {"alive": False, "age": None}  # 文件不存在 = 从未启动
    try:
        hb = load_json(hb_path) or {}
        ts = parse_ts(hb.get("ts", 0))
        return {
            "alive": True,
            "ts": ts,
            "age": time.time() - ts,
            "pid": hb.get("pid", "?"),
            "round": hb.get("round", ""),
        }
    except Exception:
        return {"alive": False, "age": None}

def queue_files(pipeline: Path, qname: str, subdir: str) -> list[dict]:
    base = pipeline / qname / subdir
    result = []
    if not base.exists():
        return result
    for f in sorted(base.glob("*.queue.json"), key=lambda p: p.stat().st_mtime):
        d = load_json(f)
        if d:
            d["_file"] = f.name
            d["_mtime"] = f.stat().st_mtime
            result.append(d)
    return result

def queue_counts(pipeline: Path, qname: str) -> tuple[int, int, int]:
    base = pipeline / qname
    p = len(list((base / "pending").glob("*.queue.json")))    if (base / "pending").exists()    else 0
    r = len(list((base / "processing").glob("*.queue.json"))) if (base / "processing").exists() else 0
    d = len(list((base / "done").glob("*.queue.json")))       if (base / "done").exists()        else 0
    return p, r, d

def board_info(sdir: Path) -> dict:
    b = load_json(sdir / "findings_board.json") or {}
    findings = b.get("findings", [])
    if isinstance(findings, dict):
        findings = list(findings.values())
    counts = {}
    no_report = 0
    top_findings = []
    for f in findings:
        sev = f.get("severity", "?").upper()
        counts[sev] = counts.get(sev, 0) + 1
        if not f.get("r0XX_ref"):
            no_report += 1
        top_findings.append(f)
    return {"total": len(findings), "counts": counts, "no_report": no_report}

def seed_info(sdir: Path) -> dict:
    r = load_json(sdir / "seed_registry.json") or {}
    seeds = r.get("seeds", {})
    if isinstance(seeds, list):
        seeds = {s.get("value", str(i)): s for i, s in enumerate(seeds)}
    total = len(seeds)
    done_seeds = sum(1 for s in seeds.values() if s.get("recon_status") == "done")
    total_dims = done_dims = 0
    for s in seeds.values():
        dims = s.get("dimensions", {})
        for v in dims.values():
            total_dims += 1
            stat = (v.get("status") if isinstance(v, dict) else v)
            if stat == "done":
                done_dims += 1
    return {"total": total, "done": done_seeds, "total_dims": total_dims, "done_dims": done_dims}

def get_oplog(sdir: Path, n: int = 14) -> list[str]:
    try:
        lines = (sdir / "oplog.md").read_text(errors="replace").splitlines()
        return [l for l in lines if l.strip()][-n:]
    except Exception:
        return []

def get_daemon_log(sdir: Path, n: int = 5) -> list[str]:
    try:
        lines = (sdir / "daemon.log").read_text(errors="replace").splitlines()
        bad = [l for l in lines if l.strip() and any(k in l for k in ("[WARNING]", "[ERROR]", "[REPORT-AUDIT]"))]
        # 去掉时间戳前缀：2026-09-05 03:50:41 或 2026-09-05 03:50:41,123 -
        def strip_ts(line):
            return re.sub(r'^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(?:,\d+)?(?: - )? ?', '', line)
        return [strip_ts(l) for l in bad[-n:]]
    except Exception:
        return []

def get_audit_issues(sdir: Path) -> list[str]:
    try:
        text = (sdir / "daemon.log").read_text(errors="replace")
        matches = re.findall(r'\[REPORT-AUDIT\].*', text)
        if matches:
            m = re.search(r'WAL 通知补写: (.+)$', matches[-1])
            if m:
                return [x.strip() for x in m.group(1).split(";") if x.strip()]
    except Exception:
        pass
    return []

def count_reports(sdir: Path) -> dict:
    reports = {}
    rdir = sdir / "reports"
    if rdir.exists():
        for sev_dir in rdir.iterdir():
            if sev_dir.is_dir():
                sev = sev_dir.name.upper()
                reports[sev] = len(list(sev_dir.glob("*.md")))
    return reports

# ── 渲染组件 ──────────────────────────────────────────────────────────────────
W_TOTAL = 110  # 全局宽度，draw() 调用前设置

def box_top(title: str = "", w: int = 0) -> str:
    w = w or W_TOTAL
    if title:
        inner = f"─ {title} " + "─" * max(0, w - 4 - len(strip_ansi(title)))
    else:
        inner = "─" * (w - 2)
    return clr(f"┌{inner}┐", DIM)

def box_bot(w: int = 0) -> str:
    w = w or W_TOTAL
    return clr("└" + "─" * (w - 2) + "┘", DIM)

def box_row(content: str, w: int = 0) -> str:
    w = w or W_TOTAL
    inner_w = w - 4
    return clr("│ ", DIM) + rpad(content, inner_w) + clr(" │", DIM)

def box_sep(w: int = 0) -> str:
    w = w or W_TOTAL
    return clr("├" + "─" * (w - 2) + "┤", DIM)

def two_col_row(left: str, right: str, lw: int, rw: int) -> str:
    lpad = rpad(left, lw)
    rpad_ = rpad(right, rw)
    return clr("│ ", DIM) + lpad + clr(" │ ", DIM) + rpad_ + clr(" │", DIM)

def two_col_top(left_title: str, right_title: str, lw: int, rw: int) -> str:
    lt = f"─ {left_title} " + "─" * max(0, lw - 2 - len(left_title))
    rt = f"─ {right_title} " + "─" * max(0, rw - 2 - len(right_title))
    return clr(f"┌{lt}┬─{rt}┐", DIM)

def two_col_sep(lw: int, rw: int) -> str:
    return clr("├" + "─" * (lw + 2) + "┼" + "─" * (rw + 2) + "┤", DIM)

def two_col_bot(lw: int, rw: int) -> str:
    return clr("└" + "─" * (lw + 2) + "┴" + "─" * (rw + 2) + "┘", DIM)

# ── 主渲染 ────────────────────────────────────────────────────────────────────
def draw(sdir: Path, w: int = 0):
    global W_TOTAL
    try:
        W_TOTAL = max(80, w or os.get_terminal_size().columns)
    except OSError:
        W_TOTAL = max(80, w or 110)
    pipeline = sdir / "pipeline"
    now_str  = datetime.now().strftime("%Y-%m-%d %H:%M:%S")

    lines = []

    # ── 标题栏 ────────────────────────────────────────────────────────────────
    title_inner = f"  ◆ XUNJIAN MONITOR ◆  target={sdir.name}  {now_str}  实时  Ctrl+C 退出  "
    pad = max(0, w - 2 - len(title_inner))
    title_inner += " " * pad
    lines.append(clr("╔" + "═" * (w - 2) + "╗", C))
    lines.append(clr("║", C) + clr(title_inner, W + BLD) + clr("║", C))
    lines.append(clr("╚" + "═" * (w - 2) + "╝", C))

    # ── DAEMON & ROLES ────────────────────────────────────────────────────────
    di   = daemon_info(sdir)
    cord = role_info(pipeline, "coordinator")
    disp = role_info(pipeline, "dispatcher")

    lines.append("")
    lines.append(box_top("DAEMON & ROLES"))

    # Daemon row
    if di["alive"] and di["hb_age"] is not None and di["hb_age"] < 30:
        d_icon = clr("●", G + BLD); d_stat = clr(f"RUNNING  pid={di['pid']}  heartbeat={int(di['hb_age'])}s ago", G + BLD)
    elif di["alive"]:
        d_icon = clr("◐", Y);       d_stat = clr(f"ALIVE  pid={di['pid']}  heartbeat 超时 {int(di.get('hb_age',0))}s", Y)
    elif di["pid"]:
        d_icon = clr("✗", R + BLD); d_stat = clr(f"DEAD   pid={di['pid']} (文件残留)", R + BLD)
    else:
        d_icon = clr("○", DIM);     d_stat = clr("未启动", DIM)
    lines.append(box_row(f"  Daemon       {d_icon}  {d_stat}"))

    for name, ri in [("Coordinator", cord), ("Dispatcher ", disp)]:
        age = ri.get("age")
        if age is None:
            icon = clr("○", DIM)
            stat = clr("未启动", DIM)
        elif age < 120:
            icon = clr("●", G + BLD)
            stat = clr(f"ALIVE  pid={ri.get('pid','?')}  {age_str(ri.get('ts',0))} ago", G + BLD)
            if ri.get("round"):
                stat += clr(f"  round={ri['round']}", DIM)
        elif age < 600:
            icon = clr("◑", Y)
            stat = clr(f"STALE  pid={ri.get('pid','?')}  {age_str(ri.get('ts',0))} ago", Y)
        else:
            icon = clr("✗", R + BLD)
            stat = clr(f"心跳停止  {age_str(ri.get('ts',0))} ago", R + BLD)
        lines.append(box_row(f"  {name}  {icon}  {stat}"))

    lines.append(box_bot())

    # ── QUEUES + FINDINGS (双栏) ───────────────────────────────────────────────
    lw = w - 46  # 左栏内容宽（约 60）
    rw = 40      # 右栏内容宽

    sp, sr, sd = queue_counts(pipeline, "scout_queue")
    cp, cr, cd = queue_counts(pipeline, "chase_queue")
    bi = board_info(sdir)
    reports = count_reports(sdir)

    scout_total = sp + sr + sd
    chase_total = cp + cr + cd

    BACKPRESSURE_LIMIT = int(os.environ.get("XJ_BACKPRESSURE_LIMIT", "200"))
    bp_active = cp >= BACKPRESSURE_LIMIT

    # 严重度顺序与颜色
    SEV_ORDER = [("CRITICAL", "CRIT"), ("HIGH", "HIGH"), ("MEDIUM", "MED "), ("LOW", "LOW "), ("INFO", "INFO")]
    counts = bi.get("counts", {})
    sev_max = max((counts.get(s, 0) for s, _ in SEV_ORDER), default=1) or 1
    bar_w = 16

    # 左栏：队列
    def q_bar(p, r, d, total, color_p, bp=False) -> str:
        bar = progbar(d, total, width=bar_w)
        p_str = clr(f"pending={p}", (R + BLD) if bp else (Y if p > 0 else DIM))
        r_str = clr(f"active={r}", G + BLD if r > 0 else DIM)
        d_str = clr(f"done={d}", DIM)
        return f"{p_str}  {r_str}  {d_str}  {bar}"

    left_rows = [
        f"  {clr('SCOUT', C + BLD)}  {clr(f'{scout_total:>4} total', DIM)}",
        f"    {q_bar(sp, sr, sd, scout_total, Y)}",
        f"  {clr('CHASE', C + BLD)}  {clr(f'{chase_total:>4} total', DIM)}",
        f"    {q_bar(cp, cr, cd, chase_total, Y, bp_active)}",
        "",
    ]
    if bp_active:
        left_rows.append(f"  {clr('⚠ BACKPRESSURE', Y + BLD)}  pending={cp} ≥ {BACKPRESSURE_LIMIT}，LOW/MED 暂停入队")
    else:
        left_rows.append(f"  {clr('压力正常', G)}  chase.pending={cp} < {BACKPRESSURE_LIMIT}")

    # 右栏：findings
    right_rows = [f"  {clr('FINDINGS', C + BLD)}  total={bi['total']}"]
    for sev, abbr in SEV_ORDER:
        cnt = counts.get(sev, 0)
        b = "█" * int(cnt / sev_max * bar_w) + "░" * (bar_w - int(cnt / sev_max * bar_w))
        right_rows.append(f"  {clr(sev_icon(sev), sev_color(sev))} {clr(abbr, sev_color(sev))}  {clr(f'{cnt:>3}', sev_color(sev) + BLD)}  {clr(b, sev_color(sev))}")
    right_rows.append(clr("  " + "─" * (rw - 2), DIM))
    no_r = bi.get("no_report", 0)
    rpt_total = sum(reports.values())
    right_rows.append(f"  报告文件  {clr(rpt_total, W + BLD)} 份  │  无报告 {clr(no_r, Y + BLD if no_r > 0 else DIM)} 条")

    # 对齐行数
    max_rows = max(len(left_rows), len(right_rows))
    left_rows  += [""] * (max_rows - len(left_rows))
    right_rows += [""] * (max_rows - len(right_rows))

    lines.append("")
    lines.append(two_col_top("QUEUES", "FINDINGS", lw, rw))
    for l, r_ in zip(left_rows, right_rows):
        lines.append(two_col_row(l, r_, lw, rw))
    lines.append(two_col_bot(lw, rw))

    # ── RECON PROGRESS ────────────────────────────────────────────────────────
    si = seed_info(sdir)
    lines.append("")
    lines.append(box_top("RECON PROGRESS"))
    seed_bar = progbar(si["done"], si["total"], width=w - 30)
    dims_bar = progbar(si["done_dims"], si["total_dims"], width=w - 30)
    lines.append(box_row(f"  {clr('Seeds', C + BLD)}   {seed_bar}"))
    lines.append(box_row(f"  {clr('Dims ', C + BLD)}   {dims_bar}"))
    lines.append(box_bot())

    # ── ACTIVE SCOUTS ─────────────────────────────────────────────────────────
    scout_active = queue_files(pipeline, "scout_queue", "processing")
    # 排除非真实 scout 文件（如 a_records.json 被错误识别）
    scout_active = [s for s in scout_active if s.get("type") == "scout_recon"]

    lines.append("")
    lines.append(box_top(f"ACTIVE SCOUTS ({len(scout_active)})"))
    if not scout_active:
        lines.append(box_row(clr("  (无)", DIM)))
    else:
        # 按 assigned_at 排序，最旧的在前
        scout_active_sorted = sorted(scout_active, key=lambda x: parse_ts(x.get("assigned_at", 0)))
        shown = scout_active_sorted[:12]
        for i, s in enumerate(shown, 1):
            seed_val = s.get("seed_value") or s.get("seed") or "?"
            dim      = s.get("dimension", "?")
            gen      = s.get("generation", "?")
            ts       = parse_ts(s.get("assigned_at", 0))
            age      = age_str(ts) if ts else "?"
            acol     = age_color(ts) if ts else DIM
            seed_disp = clr(f"{seed_val[:28]:<28}", W)
            dim_disp  = clr(f"{dim[:16]:<16}", M)
            gen_disp  = clr(f"{gen:<3}", DIM)
            age_disp  = clr(f"{age:>8}", acol)
            lines.append(box_row(f"  {clr(f'#{i:02d}', DIM)}  {seed_disp}  dim={dim_disp}  {gen_disp}  {age_disp} ago"))
        if len(scout_active_sorted) > 12:
            lines.append(box_row(clr(f"  … 另有 {len(scout_active_sorted) - 12} 个 scout 进行中", DIM)))
    lines.append(box_bot())

    # ── ACTIVE ATTACKERS ──────────────────────────────────────────────────────
    chase_active = queue_files(pipeline, "chase_queue", "processing")

    lines.append("")
    lines.append(box_top(f"ACTIVE ATTACKERS ({len(chase_active)})"))
    if not chase_active:
        lines.append(box_row(clr("  (无)", DIM)))
    else:
        chase_sorted = sorted(chase_active, key=lambda x: (
            {"high": 0, "medium": 1, "low": 2}.get(x.get("priority", "low"), 3),
            parse_ts(x.get("assigned_at", 0))
        ))
        shown = chase_sorted[:12]
        for i, c in enumerate(shown, 1):
            pri     = (c.get("priority") or "?").upper()
            target  = c.get("target") or c.get("target_url") or "?"
            src     = c.get("source") or "?"
            seed    = c.get("seed") or "?"
            ts      = parse_ts(c.get("assigned_at", 0))
            age     = age_str(ts) if ts else "?"
            acol    = age_color(ts) if ts else DIM

            pri_col = sev_color(pri) if pri in ("CRITICAL", "HIGH") else (C if pri == "MEDIUM" else DIM)
            pri_disp   = clr(f"{pri[:4]:<6}", pri_col + BLD)
            target_disp = clr(f"{target[:36]:<36}", W)
            src_disp   = clr(f"{src[:18]:<18}", DIM)
            age_disp   = clr(f"{age:>8}", acol)
            lines.append(box_row(f"  {clr(f'#{i:02d}', DIM)}  [{pri_disp}]  {target_disp}  via {src_disp}  {age_disp} ago"))
        if len(chase_sorted) > 12:
            lines.append(box_row(clr(f"  … 另有 {len(chase_sorted) - 12} 个 attacker 进行中", DIM)))
    lines.append(box_bot())

    # ── REPORT AUDIT ──────────────────────────────────────────────────────────
    issues = get_audit_issues(sdir)
    lines.append("")
    if issues:
        lines.append(box_top(f"REPORT AUDIT  {clr(f'{len(issues)} issues', Y + BLD)}"))
        for iss in issues[:10]:
            # 格式: r019-some-name.md[CRITICAL]: 缺 §11...
            m = re.match(r'(r\d+)(-[^[]+)?\[(\w+)\]: (.*)', iss)
            if m:
                rnum, _name, sev, detail = m.group(1), m.group(2) or "", m.group(3), m.group(4)
                # 截短文件名显示
                fname = (rnum + (_name or ""))[:30]
                missing_parts = ", ".join(
                    p.strip().replace("(语义)", "").replace("(仅0个<5)", "")
                    for p in detail.replace("缺 ", "").split(", ")
                )[:w - 48]
                row = (f"  {clr(fname, W + BLD)}"
                       f"  {clr(f'[{sev[:4]}]', sev_color(sev) + BLD)}"
                       f"  {clr('缺', Y)} {clr(missing_parts, Y)}")
            else:
                row = f"  {clr(iss[:w-6], Y)}"
            lines.append(box_row(row))
        if len(issues) > 10:
            lines.append(box_row(clr(f"  … 另有 {len(issues) - 10} 条", DIM)))
    else:
        lines.append(box_top("REPORT AUDIT"))
        lines.append(box_row(clr("  ✓ 所有报告已通过审计", G)))
    lines.append(box_bot())

    # ── FLAGS ─────────────────────────────────────────────────────────────────
    freeze = (pipeline / "FREEZE.flag").exists()
    alert  = (sdir / "ALERT.md").exists()
    if freeze or alert:
        lines.append("")
        lines.append(box_top("FLAGS"))
        if freeze:
            lines.append(box_row(clr("  ⚠ FREEZE.flag  扩面/调度器复活已暂停", Y + BLD)))
        if alert:
            lines.append(box_row(clr("  🚨 ALERT.md    有角色连续死亡，需人工介入！", R + BLD)))
        lines.append(box_bot())

    # ── RECENT ACTIVITY ───────────────────────────────────────────────────────
    oplog = get_oplog(sdir, 14)
    lines.append("")
    lines.append(box_top("RECENT ACTIVITY  (oplog)"))
    if not oplog:
        lines.append(box_row(clr("  (空)", DIM)))
    else:
        for line in oplog:
            if "CRITICAL" in line or "🚨" in line:
                col = R + BLD
            elif "HIGH" in line or "🔴" in line or "不合格" in line:
                col = Y
            elif "harvest" in line or "done" in line.lower():
                col = G + DIM
            elif "report-audit" in line:
                col = Y + DIM
            else:
                col = DIM
            lines.append(box_row(clr(f"  {line[:w-6]}", col)))
    lines.append(box_bot())

    # ── DAEMON LOG (告警/错误) ─────────────────────────────────────────────────
    daemon_warns = get_daemon_log(sdir, 6)
    if daemon_warns:
        lines.append("")
        lines.append(box_top("DAEMON ALERTS"))
        for line in daemon_warns:
            col = R + BLD if "[ERROR]" in line else Y if "[WARNING]" in line else DIM
            lines.append(box_row(clr(f"  {line[:w-6]}", col)))
        lines.append(box_bot())

    # ── 输出 ──────────────────────────────────────────────────────────────────
    os.system("clear")
    print("\n".join(lines))

# ── inotify 封装 ──────────────────────────────────────────────────────────────
_libc = ctypes.CDLL(ctypes.util.find_library("c"), use_errno=True)

IN_MODIFY     = 0x00000002
IN_CLOSE_WRITE= 0x00000008
IN_MOVED_TO   = 0x00000080
IN_CREATE     = 0x00000100
IN_DELETE     = 0x00000200
IN_WATCH_MASK = IN_MODIFY | IN_CLOSE_WRITE | IN_MOVED_TO | IN_CREATE | IN_DELETE

_EVENT_HEADER = struct.Struct("iIII")  # wd, mask, cookie, len

def _inotify_setup(dirs: list[Path]) -> int:
    """创建 inotify fd，监听所有存在的目录。返回 fd。"""
    fd = _libc.inotify_init1(os.O_NONBLOCK)
    if fd < 0:
        raise OSError(ctypes.get_errno(), "inotify_init1 failed")
    for d in dirs:
        if d.exists():
            _libc.inotify_add_watch(fd, str(d).encode(), IN_WATCH_MASK)
    return fd

def _drain(fd: int):
    """读取并丢弃 inotify fd 上的所有待处理事件。"""
    try:
        while True:
            buf = os.read(fd, 4096)
            if not buf:
                break
    except BlockingIOError:
        pass

def _watched_dirs(sdir: Path) -> list[Path]:
    pipeline = sdir / "pipeline"
    dirs = [sdir, pipeline]
    for q in ("scout_queue", "chase_queue"):
        for sub in ("pending", "processing", "done"):
            dirs.append(pipeline / q / sub)
    for sev in ("CRITICAL", "HIGH", "MEDIUM", "LOW", "INFO", "CEILING"):
        dirs.append(sdir / "reports" / sev)
    return dirs

# ── 入口 ──────────────────────────────────────────────────────────────────────
DEBOUNCE = 0.25   # 事件触发后等待 250ms 让多个变更聚合后再重绘
HEARTBEAT = 10.0  # inotify 静默超过 10s 时也强制刷新（防漏）

def main():
    parser = argparse.ArgumentParser(description="xunjian 实时监控面板（inotify 驱动，文件一变即刷）")
    parser.add_argument("--sdir", required=True, help="xunjian 会话目录 (SDIR)")
    args = parser.parse_args()

    sdir = Path(args.sdir).resolve()
    if not sdir.exists():
        print(f"ERROR: sdir 不存在: {sdir}", file=sys.stderr)
        sys.exit(1)

    signal.signal(signal.SIGINT, lambda *_: (print("\n\n退出监控。"), sys.exit(0)))

    ifd = _inotify_setup(_watched_dirs(sdir))

    draw(sdir)  # 启动时立即渲染一次

    while True:
        # 等待 inotify 事件，最多 HEARTBEAT 秒
        ready, _, _ = select.select([ifd], [], [], HEARTBEAT)
        if ready:
            _drain(ifd)
            # debounce：短时间内可能有大量连续写入，稍等一下聚合
            time.sleep(DEBOUNCE)
            _drain(ifd)  # 再清一次 debounce 期间累积的事件
        # ready 为空则是 HEARTBEAT 超时，直接重绘即可
        draw(sdir)

if __name__ == "__main__":
    main()
