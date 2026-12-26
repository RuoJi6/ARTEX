#!/usr/bin/env python3
"""
xunjian UserPromptSubmit Hook (optimized from research-kit)
------------------------------------------------------------
核心优化：每轮注入从 12-16K tokens 降至 300-500 tokens
- 砍掉 directive 块（SKILL.md 已在 context，不需要每轮复读）
- watchdog 检查从每轮改为每5轮
- findings_board 摘要只在首次工作轮和 compact 恢复时注入
- SKILL.md 刷新间隔从10轮改为20轮
"""
import sys, json, os, re

_CANDIDATE_DIRS = ["/root/skill_dev/xunjian-master-0811", "/root/.claude/skills/xunjian"]
BASE_DIR = next((d for d in _CANDIDATE_DIRS if os.path.isdir(d)), _CANDIDATE_DIRS[-1])
SESSIONS_DIR = "/tmp/xj_sessions"
LATEST_PTR = "/tmp/xj_latest_session"

WATCHDOG_INTERVAL = 5
SKILL_REFRESH_INTERVAL = 20

# 方案1: 微规则轮换 — 每轮注入一条核心铁律，5轮覆盖全部红线
MICRO_RULES = [
    "线索即派兵:scout发现资产立刻spawn attacker,不经dispatcher",
    "发现必追到天花板:自审Q1-Q10全答完才能宣告天花板",
    "双轨出击:侦察扩面+攻击深挖同时,禁止只做其一",
    "障碍必突破:WAF→绕过|403→6种方法|卡住→头脑风暴≥2轮",
    "attacker自续:追完一条找board下一个,不存在等待状态",
]

KNOWN_MODES = {"apk", "web", "recon", "rce", "attack", "audit", "cloud", "full", "default", "stop"}

MODE_FILES = {
    "apk":    ["SKILL.md", "REF_APK.md", "REF_RCE.md"],
    "web":    ["SKILL.md", "REF_WEBAPP.md", "REF_RCE.md"],
    "recon":  ["SKILL.md", "REF_RECON.md"],
    "rce":    ["SKILL.md", "REF_RCE.md"],
    "attack": ["SKILL.md", "REF_ATTACKS.md", "REF_RCE.md"],
    "audit":  ["SKILL.md", "REF_AUDIT.md", "REF_RCE.md"],
    "cloud":  ["SKILL.md", "REF_CLOUD.md", "REF_RCE.md"],
    "full":   ["SKILL.md", "REF_APK.md", "REF_ATTACKS.md", "REF_WEBAPP.md",
               "REF_RECON.md", "REF_RCE.md", "REF_AUDIT.md", "REF_CLOUD.md"],
    "default":["SKILL.md", "REF_RCE.md"],
}

MODE_DESC = {
    "apk":    "APK逆向 + RCE猎杀",
    "web":    "Web攻击面 + RCE猎���",
    "recon":  "资产搜集完整手册",
    "rce":    "RCE猎杀专项",
    "attack": "Android组件/JWT/Firebase + RCE猎杀",
    "audit":  "代码审计：静态+动态",
    "cloud":  "云安全：AWS/GCP/K8s",
    "full":   "全模块加载",
    "default":"核心心态 + RCE��杀",
}

# 自然语言 → 模式
NL_HINTS = [
    ("recon",  ["资产搜集", "信息收集", "子域名", "fofa", "subfinder", "amass",
                "域名", "recon", "侦察", "测绘", "先搜集", "先收集"]),
    ("cloud",  ["aws", "gcp", "azure", "k8s", "kubernetes", "云", "s3", "iam",
                "cloud", "容器逃逸", "etcd"]),
    ("audit",  ["代码审计", "源码", "source code", "白盒", "审计", "静态分析",
                "代码分析", "review", "code review", "gadget", "污点分析"]),
    ("rce",    ["rce", "命令注入", "命令执行", "getshell", "get shell", "拿shell",
                "ssti", "ssrf", "文件上传", "upload", "反弹shell", "webshell",
                "log4j", "代码执行"]),
    ("apk",    ["apk", "逆向", "反编译", "jadx", "smali", "dex", "frida",
                "脱壳", "android", "app逆向", "移动端", "ipa"]),
    ("attack", ["jwt", "firebase", "序列化", "deserialization", "组件",
                "activity", "intent", "deeplink", "broadcast", "provider"]),
    ("web",    ["web", "网站", "接口", "burp", "sql注入", "注入", "xss",
                "http", "api漏洞", "web端", "后台"]),
]

def mode_from_nl(text):
    text_lower = text.lower()
    for mode, keywords in NL_HINTS:
        for kw in keywords:
            if kw in text_lower:
                return mode
    return "apk"

# 中途方向切换（精简，只保留高信号模式）
PIVOT_SIGNALS = [
    ("rce", [r"往\s*rce", r"转.*rce", r"重点.*rce", r"getshell", r"拿.*shell"]),
    ("recon", [r"开始\s*搜集", r"先\s*recon", r"做.*资产.*搜集", r"扩大.*资产"]),
    ("audit", [r"审计.*代码", r"代码.*审计", r"白盒", r"看.*源码"]),
    ("cloud", [r"转.*云", r"aws.*配置", r"k8s", r"iam.*提权"]),
    ("web", [r"转.*web", r"看.*web", r"开始.*接口.*测试"]),
    ("apk", [r"回到.*apk", r"继续.*逆向"]),
]

def detect_pivot(prompt, current_mode):
    p = prompt.lower()
    for target_mode, patterns in PIVOT_SIGNALS:
        if target_mode == current_mode:
            continue
        for pat in patterns:
            if re.search(pat, p):
                return target_mode
    return None

def detect_trigger(prompt):
    m = re.search(r"/xunjian(?:\s+(.+))?", prompt, re.IGNORECASE)
    if not m:
        return None, False
    arg = (m.group(1) or "").strip().lower()
    if not arg:
        return "full", False
    if arg == "stop" or arg.startswith("stop "):
        return "stop", True
    if arg == "refresh":
        return None, False
    if arg in KNOWN_MODES:
        return arg, False
    for mode in KNOWN_MODES:
        if mode in ("stop", "default"):
            continue
        if arg.startswith(mode + " ") or arg.startswith(mode + "，"):
            return mode, False
    return mode_from_nl(arg), False

def read_files(filenames):
    parts = []
    for fn in filenames:
        path = os.path.join(BASE_DIR, fn)
        try:
            with open(path, "r", encoding="utf-8") as f:
                content = f.read()
            parts.append(f"\n{'='*40}\n# [{fn}]\n{'='*40}\n{content}")
        except Exception as e:
            parts.append(f"\n[WARN] 无法读取 {fn}: {e}")
    return "".join(parts)

def get_session_dir(conv_id):
    short_id = conv_id[:8] if conv_id else "default"
    return os.path.join(SESSIONS_DIR, short_id)

def sp(session_dir, filename):
    return os.path.join(session_dir, filename)

def find_active_session(current_conv_id):
    if current_conv_id:
        d = get_session_dir(current_conv_id)
        sf = sp(d, "session.json")
        if os.path.exists(sf):
            try:
                with open(sf) as f:
                    return d, json.load(f)
            except Exception:
                pass
    if os.path.exists(LATEST_PTR):
        try:
            with open(LATEST_PTR) as f:
                old_dir = f.read().strip()
            sf = sp(old_dir, "session.json")
            if os.path.exists(sf):
                with open(sf) as f:
                    return old_dir, json.load(f)
        except Exception:
            pass
    return None, None

def save_session(session_dir, mode, turn_count=0, last_watchdog_turn=0, conv_id=None):
    os.makedirs(session_dir, exist_ok=True)
    try:
        with open(sp(session_dir, "session.json"), "w") as f:
            json.dump({
                "mode": mode,
                "turn_count": turn_count,
                "last_watchdog_turn": last_watchdog_turn,
                "conv_id": conv_id,
            }, f)
        with open(LATEST_PTR, "w") as f:
            f.write(session_dir)
    except Exception:
        pass

def get_findings_summary(findings_board_file, brief=False):
    """读取 findings_board 生成摘要。brief=True 时只返回统计行。"""
    if not os.path.exists(findings_board_file):
        return ""
    try:
        with open(findings_board_file, "r", encoding="utf-8") as f:
            fb = json.load(f)
        findings = fb.get("findings", [])
        surface = fb.get("attack_surface", [])
        chains = fb.get("chains", [])
        unclaimed = [a for a in surface if not a.get("assigned_to") and a.get("status") in (None, "discovered")]



        if brief:
            line = f"FB:{len(findings)}F/{len(surface)}A/{len(chains)}C"
            if unclaimed:
                ids = ",".join(a.get('id', '?') for a in unclaimed[:3])
                line += f"|⚠️{len(unclaimed)}unclaimed({ids})"
            # 🔴 种子链循环状态
            seed_n = len(surface)
            find_n = len(findings)
            if seed_n > 0 and find_n < seed_n:
                line += f"|🔴种子链:{seed_n}种子/{find_n}F(种子>F,继续spawn蜂群+循环)"
            return line

        # 完整摘要（仅在首次工作轮/compact恢复时使用）
        lines = []
        for fd in findings[-10:]:
            lines.append(f"  {fd.get('id','?')} | {fd.get('severity','?')} | {fd.get('summary', fd.get('type','?'))[:60]}")
        for a in surface[-5:]:
            assigned = a.get('assigned_to', '未认领')
            lines.append(f"  {a.get('id','?')} | {a.get('type','?')} | {a.get('asset','?')[:40]} | {assigned}")
        summary = f"[FINDINGS BOARD] {len(findings)}条发现, {len(surface)}个资产, {len(chains)}条链\n" + "\n".join(lines)
        if unclaimed:
            ids = ", ".join(f"{a.get('id','?')}({a.get('asset','?')[:20]})" for a in unclaimed[:5])
            summary += f"\n⚠️ 未认领资产({len(unclaimed)}): {ids} → spawn attacker"
        return summary
    except Exception:
        return ""


def auto_harvest_inbox(sdir, findings_board_file):
    """扫 findings/inbox/F*_DETAIL.md（attacker直接写的DETAIL文件），将未入board的finding收割入board。"""
    import glob as _glob
    # 🔴 daemon 活着时让位（时间互斥）：daemon._harvest_inbox 是常驻主收割者（持跨进程锁），
    # hook 若同时收 → 同一 DETAIL 文件双 rename(.harvested) 竞态 + board 双写丢更新。
    # daemon 心跳 30s 内新鲜 = daemon 在跑 → hook 跳过。hook 只做 daemon 死后的兜底收割。
    try:
        _hb = os.path.join(sdir, "daemon_heartbeat")
        if os.path.exists(_hb):
            from datetime import datetime as _dtn, timezone as _tz
            _d = json.loads(open(_hb).read())
            _ts = _d.get("ts")
            if _ts and (_dtn.now(_tz.utc) - _dtn.fromisoformat(_ts)).total_seconds() < 30:
                return 0, []
    except Exception:
        pass  # 心跳缺失/损坏 → daemon 不在，继续兜底收割
    inbox_dir = os.path.join(sdir, "findings", "inbox")
    if not os.path.isdir(inbox_dir):
        return 0, []
    detail_files = _glob.glob(os.path.join(inbox_dir, "F*_DETAIL.md"))
    if not detail_files:
        return 0, []
    if not os.path.exists(findings_board_file):
        return 0, []
    # 🔴 跨进程 board 锁（与 bin/board_add.py / queue_daemon._harvest_inbox 同一把）：
    # 读-处理-写全程持锁，防三方写者 read-modify-write 丢更新
    import fcntl as _fcntl
    _lf = open(findings_board_file + ".lock", "a+")
    _fcntl.flock(_lf, _fcntl.LOCK_EX)
    try:
        try:
            with open(findings_board_file, "r", encoding="utf-8") as f:
                board = json.load(f)
        except Exception:
            return 0, []

        findings = board.get("findings", [])
        existing_ids = {str(fd.get('id', '')) for fd in findings}
        existing_nums = []
        for fd in findings:
            fid = str(fd.get('id', ''))
            m = re.match(r'[Ff](\d+)', fid)
            if m:
                existing_nums.append(int(m.group(1)))

        harvested = []
        for df in sorted(detail_files)[:50]:
            try:
                fname = os.path.basename(df)
                fid_match = re.match(r'(F[0-9T]+)_DETAIL\.md', fname)
                if not fid_match:
                    continue
                fid_str = fid_match.group(1)
                if fid_str in existing_ids:
                    continue

                with open(df, "r", encoding="utf-8") as f:
                    content_md = f.read()

                fd = {"id": fid_str, "status": "unverified", "source_detail": fname}

                fm = re.match(r'^---\s*\n(.*?)\n---', content_md, re.DOTALL)
                if fm:
                    for line in fm.group(1).split('\n'):
                        if ':' in line:
                            k, v = line.split(':', 1)
                            k = k.strip().lower()
                            v = v.strip().strip('"').strip("'")
                            if k in ('id','title','severity','target_url','target','evidence','discovered_by','status','type','cwe'):
                                fd[k] = v

                if 'title' not in fd or not fd.get('title'):
                    for line in content_md.split('\n'):
                        line = line.strip()
                        if line.startswith('# '):
                            fd['title'] = line[2:102]
                            break
                if 'severity' not in fd:
                    cl = content_md.lower()
                    if 'critical' in cl:
                        fd['severity'] = 'critical'
                    elif 'high' in cl:
                        fd['severity'] = 'high'
                    elif 'medium' in cl:
                        fd['severity'] = 'medium'
                    else:
                        fd['severity'] = 'medium'
                if 'target_url' not in fd:
                    m2 = re.search(r'https?://[^\s\'"<>]+', content_md)
                    if m2:
                        fd['target_url'] = m2.group(0)[:200]
                if 'evidence' not in fd:
                    code_blocks = re.findall(r'```\w*\n(.*?)```', content_md, re.DOTALL)
                    if code_blocks:
                        fd['evidence'] = code_blocks[0][:500]

                import glob as _g2
                for sev_dir in ['CRITICAL','HIGH','MEDIUM','LOW']:
                    pattern = os.path.join(sdir, 'reports', sev_dir, 'r*.md')
                    matches = [m3 for m3 in _g2.glob(pattern) if fid_str.lower() in os.path.basename(m3).lower()]
                    if matches:
                        fd['r0XX_ref'] = os.path.basename(matches[0])
                        fd['status'] = 'verified'
                        break

                from datetime import datetime as _dt
                fd['recorded_at'] = _dt.utcnow().strftime('%Y-%m-%dT%H:%M:%SZ')
                existing_ids.add(fid_str)
                findings.append(fd)
                harvested.append("{fid}({sev}) {title}".format(
                    fid=fid_str, sev=fd.get('severity','?'), title=str(fd.get('title',''))[:40]))

            except Exception:
                continue

        if not harvested:
            return 0, []

        board['findings'] = findings
        try:
            tmp = findings_board_file + '.tmp'
            with open(tmp, 'w', encoding='utf-8') as f:
                json.dump(board, f, ensure_ascii=False, indent=2)
            os.replace(tmp, findings_board_file)
        except Exception:
            return 0, []

        return len(harvested), harvested
    finally:
        _fcntl.flock(_lf, _fcntl.LOCK_UN)
        _lf.close()

def scan_new_seeds(sdir, findings_board_file):
    """🔴🔴🔴 检测新种子增长（种子动态更新，全员可加）。
    每轮对比上轮种子数，有新种子 → 强制注入「立即派侦察员+攻击手全维度作业」。"""
    try:
        seed_count_file = os.path.join(sdir, ".seed_count_cache")
        # 读当前种子数
        current_seeds = 0
        new_seed_details = []
        if os.path.exists(findings_board_file):
            with open(findings_board_file, "r", encoding="utf-8") as f:
                board = json.load(f)
            surface = board.get("attack_surface", [])
            current_seeds = len(surface)
            # 找最近添加的种子（没有 assigned_to 或 status=discovered = 新种子未展开）
            new_seeds = [a for a in surface
                         if not a.get("assigned_to")
                         or str(a.get("status","")).lower() in ("discovered","new","")]
            for ns in new_seeds[:10]:
                asset = ns.get("asset", ns.get("ip", ns.get("url", "?")))
                atype = ns.get("type", "?")
                new_seed_details.append(f"  {ns.get('id','?')}({atype}) {str(asset)[:40]}")

        # 读上轮缓存
        prev_count = 0
        if os.path.exists(seed_count_file):
            try:
                with open(seed_count_file, "r") as f:
                    prev_count = int(f.read().strip())
            except Exception:
                prev_count = 0

        # 更新缓存
        with open(seed_count_file, "w") as f:
            f.write(str(current_seeds))

        # 检测新种子
        delta = current_seeds - prev_count
        if delta > 0 or new_seed_details:
            lines = []
            if delta > 0:
                lines.append(f"🔴🔴🔴 [新种子检测] 种子数 {prev_count}→{current_seeds}（+{delta} 新种子）")
                lines.append("→ 任何 agent 发现新种子 = 立即派侦察员（全维度蜂群）+ 攻击手（HIGH 种子）作业！")
                lines.append("→ 每个新种子 = 1 套全维度蜂群（30维度，1 维度 1 scout）+ HIGH 种子配 attacker")
                lines.append("→ 禁止'种子发现了不展开'= 攻击面丢失 = 红线 = 判 D")
            if new_seed_details:
                lines.append(f"→ 未展开种子（无 assigned_to / status=discovered）{len(new_seed_details)} 个:")
                lines.extend(new_seed_details)
                lines.append("→ team-lead 立即为每个未展开种子 spawn 全维度蜂群！dispatcher 立即派 attacker！")
            return "\n".join(lines)
        return ""
    except Exception:
        return ""


def scan_poc_quality(sdir):
    """🔴🔴🔴 扫描 reports/ 中 r0XX 的 PoC 格式质量（代码强制，不靠 LLM）。
    检查每个 r0XX.md 的 §3 PoC：curl 命令/response 原文/占位符/凭据暴露/×N 概括/...截断。"""
    try:
        import glob as _glob
        issues = []
        for sev_dir in ['CRITICAL', 'HIGH']:
            rdir = os.path.join(sdir, 'reports', sev_dir)
            if not os.path.isdir(rdir):
                continue
            for rpath in _glob.glob(os.path.join(rdir, 'r*.md')):
                fname = os.path.basename(rpath)
                try:
                    with open(rpath, 'r', encoding='utf-8') as f:
                        content = f.read()
                except Exception:
                    continue

                # 提取 §3 PoC 部分
                poc_start = content.find('§3')
                if poc_start < 0:
                    poc_start = content.find('PoC')
                if poc_start < 0:
                    poc_start = content.find('## PoC')
                if poc_start < 0:
                    issues.append(f"  {fname}: ❌ 无 §3 PoC 章节")
                    continue
                poc = content[poc_start:content.find('§4', poc_start) if content.find('§4', poc_start) > 0 else len(content)]

                # ① 有没有 curl 命令
                if 'curl ' not in poc and 'requests.' not in poc:
                    issues.append(f"  {fname}: ❌ §3 无 curl/requests 命令（必须完整发包命令）")

                # ② 有没有完整 HTTP 响应（HTTP/1.x 状态行 或 响应体）
                has_response = bool(re.search(r'HTTP/\d', poc))
                if not has_response:
                    # 也检查是否有 json 响应块（有些只贴 body）
                    has_body = bool(re.search(r'```\s*\n\s*[\[{]', poc))
                    if not has_body:
                        issues.append(f"  {fname}: ❌ §3 无完整 response（必须贴 HTTP/1.x 状态行+Header+Body 原文）")

                # ③ 有没有 ... 截断（在 PoC 响应区域）
                if '...' in poc or '……' in poc:
                    issues.append(f"  {fname}: ❌ §3 response 含 ... 截断（禁止省略，必须逐字节完整）")

                # ④ 有没有 <占位符>
                placeholders = re.findall(r'<[A-Z][^>]*>', poc)
                if placeholders:
                    issues.append(f"  {fname}: ❌ §3 含占位符 {placeholders[:3]}（必须替换为实际值）")

                # ⑤ 有没有代理凭据明文
                if re.search(r'--proxy\s+http://[^$\s]+:[^$\s]+@', poc):
                    issues.append(f"  {fname}: ❌ §3 代理凭据明文暴露（必须用 $PROXY 环境变量）")

                # ⑥ 有没有 ×N 概括
                if re.search(r'×\d', poc) or re.search(r'x\d+\s*\(用户', poc):
                    issues.append(f"  {fname}: ❌ §3 response ×N 概括（每条必须完整）")

                # ⑦ 有没有"详见 evidence"代替贴原文
                if re.search(r'详见.*evidence|完整.*见.*evidence|参见.*evidence', poc) and 'HTTP/' not in poc:
                    issues.append(f"  {fname}: ❌ §3 只写'详见evidence'不贴 response 原文（必须贴）")

        if not issues:
            return ""
        lines = [f"🔴🔴🔴 [PoC 质量检查] 发现 {len(issues)} 个 PoC 格式问题（reports/ 中 r0XX）:"]
        lines.append("→ 每个 r0XX 的 §3 PoC 必须含：完整 curl 命令 + 完整 response 原文（HTTP 状态行+Header+Body 逐字节）")
        lines.append("→ 禁止：...截断 / <占位符> / 代理凭据明文 / ×N概括 / 只写'详见evidence'不贴原文")
        lines.append("→ 违反 = 报告不合格 = 监工判 D = 退回重写")
        lines.extend(issues[:20])
        if len(issues) > 20:
            lines.append(f"  ... 还有 {len(issues)-20} 个问题")
        return "\n".join(lines)
    except Exception:
        return ""



def scan_resident_agents(sdir, findings_board_file):
    """检查 dispatcher 是否存活（新架构只需 dispatcher 调度）。"""
    try:
        agents_dir = os.path.join(sdir, "progress", "agents")
        agent_file = os.path.join(agents_dir, "dispatcher.json")
        if not os.path.exists(agent_file):
            return (
                "🔴🔴🔴 [dispatcher 缺失]\n"
                "→ dispatcher 无台账 = 未spawn或已死 = 种子路由/任务调度断链\n"
                "→ team-lead 立即 spawn dispatcher（subagent_type='dispatcher', model='sonnet'）"
            )
        try:
            import json as _j2
            with open(agent_file, 'r', encoding='utf-8') as f:
                d = _j2.load(f)
            timeline = d.get('timeline', [])
            if timeline:
                last = timeline[-1]
                last_status = last.get('status', '')
                if last_status not in ('active', 'in_progress', 'done', 'complete'):
                    return (
                        f"⚠️ [dispatcher 状态异常] 最后状态={last_status}（非活跃）\n"
                        "→ 如超过5分钟无心跳更新，重spawn dispatcher"
                    )
        except Exception:
            return "⚠️ [dispatcher 台账损坏] 建议重spawn"
        return ""
    except Exception:
        return ""


def scan_lifecycle_gaps(sdir, findings_board_file):
    """新架构生命周期缺口检测：发现 → attacker追击 → 报告落地（无验证阶段）。"""
    if not os.path.exists(findings_board_file):
        return ""
    try:
        import glob as _glob
        with open(findings_board_file, "r", encoding="utf-8") as f:
            board = json.load(f)
        findings = board.get("findings", [])

        # ① 有finding但没有r0XX报告（attacker没有写完整报告）
        no_report = [fd for fd in findings
                     if str(fd.get('severity','')).lower() in ('critical','high')
                     and not fd.get('r0XX_ref')
                     and str(fd.get('status','')).lower() not in ('false_positive','excluded')]

        # ② 有finding没有对应 chase_queue 任务（daemon或scout应已处理，如果没有则漏网）
        chase_pending_dir = os.path.join(sdir, 'pipeline', 'chase_queue', 'pending')
        chase_fids = set()
        if os.path.isdir(chase_pending_dir):
            for qf in _glob.glob(os.path.join(chase_pending_dir, '*.queue.json')):
                try:
                    raw = json.load(open(qf))
                    p = raw.get('payload', raw)
                    fid = str(p.get('finding_id', ''))
                    if fid: chase_fids.add(fid)
                except Exception:
                    pass

        # 没有r0XX也没有在chase_queue的 = 漏网
        orphan = [fd for fd in no_report
                  if str(fd.get('id','')) not in chase_fids]

        lines = []
        if no_report:
            lines.append(f"🔴🔴🔴 [报告缺口] {len(no_report)} 个 HIGH/CRITICAL finding 无 r0XX 报告:")
            for fd in no_report[:8]:
                in_queue = "✅在chase_queue" if str(fd.get('id','')) in chase_fids else "❌未入队"
                lines.append(f"  {fd.get('id','?')}({fd.get('severity','?')}) {str(fd.get('title',''))[:40]} {in_queue}")
            if len(no_report) > 8:
                lines.append(f"  ... 还有 {len(no_report)-8} 个")
            lines.append("→ attacker需追到天花板后直接写 reports/{SEVERITY}/r{NNN}-{name}-{SEVERITY}.md")

        if orphan:
            lines.append(f"\n🔴🔴🔴 [漏网finding — 未入chase_queue] {len(orphan)} 个高危finding既无报告也不在队列:")
            for fd in orphan[:5]:
                lines.append(f"  {fd.get('id','?')}({fd.get('severity','?')}) [{str(fd.get('target_url',fd.get('target','')))[:35]}]")
            lines.append("→ daemon _assign_attackers() 应自动入队；若未处理，team-lead手动spawn attacker")
            # 生成可直接执行的spawn命令
            lines.append("\n```python")
            for fd in orphan[:3]:
                fid = fd.get('id','?')
                target = str(fd.get('target_url',fd.get('target','?')))[:60]
                lines.append(f"Agent(subagent_type='attacker', prompt='SDIR: {sdir}\n目标: {target}\nFinding ID: {fid}\n读 findings_board.json 和 findings/{fid}_DETAIL.md，追到天花板。')")
            lines.append("```")

        return "\n".join(lines) if lines else ""
    except Exception:
        return ""


def auto_inject_action_queue(sdir, findings_board_file):
    """从磁盘状态生成具体行动队列。只扫 chase_queue + 未分配高优资产。"""
    import glob as _vglob
    actions = []

    # ① 扫 chase_queue/pending
    chase_pending = sorted(_vglob.glob(os.path.join(sdir, 'pipeline', 'chase_queue', 'pending', '*.queue.json')))
    for qf in chase_pending[:5]:
        try:
            raw = json.load(open(qf))
            p = raw.get('payload', raw)
            fid = str(p.get('finding_id', '?'))
            sev = str(p.get('severity', '?'))
            target = str(p.get('target_url', p.get('target', '?')))[:50]
            task_type = str(p.get('type', 'chase'))
            qname = os.path.basename(qf)[:20]
            label = fid if fid != '?' else target[:30]
            prompt_body = (
                f"SDIR: {sdir}\n"
                f"Finding ID: {fid}\n"
                f"目标: {target}\n"
                f"queue文件: {os.path.basename(qf)}\n\n"
                f"读 {sdir}/findings_board.json 和 findings/{fid}_DETAIL.md（如有）。\n"
                f"你是自主猎手，读完上下文自己决定从哪里开始、往哪里走。\n"
                f"追到天花板，自审Q1-Q10全部回答，才能退出。\n"
                f"报告直接写 reports/SEVERITY/rNNN-name-SEVERITY.md"
            )
            call_str = (
                f"Agent(name='attacker-{qname[:8]}', subagent_type='attacker', model='sonnet',\n"
                f"      prompt='''{prompt_body}''')"
            )
            actions.append((0, f"{task_type}({sev}): {label}", call_str))
        except Exception:
            pass

    # ② 未分配高优资产
    if os.path.exists(findings_board_file):
        try:
            board_data = json.load(open(findings_board_file))
            surface = board_data.get('attack_surface', [])
            active_attackers = 0
            ledger_path = os.path.join(sdir, 'progress', 'project_ledger.json')
            if os.path.exists(ledger_path):
                try:
                    ledger = json.load(open(ledger_path))
                    active_attackers = sum(
                        1 for a in ledger.get('agents', {}).values()
                        if a.get('role') == 'attacker' and a.get('status') == 'active'
                    )
                except Exception:
                    pass
            unassigned = [
                a for a in surface
                if str(a.get('priority', '')).lower() in ('high', 'critical')
                and not a.get('assigned_to')
                and str(a.get('status', '')).lower() not in ('done', 'exhausted', 'ceiling')
            ]
            for asset in unassigned[:3]:
                if active_attackers >= 12:
                    break
                aid = str(asset.get('id', '?'))
                sev = str(asset.get('priority', 'high')).upper()
                target = str(asset.get('url', asset.get('ip', '?')))[:80]
                svc = str(asset.get('service', asset.get('host', '?')))[:60]
                prompt_body2 = (
                    f"SDIR: {sdir}\n"
                    f"目标: {target}\n"
                    f"服务: {svc}\n\n"
                    f"读 {sdir}/findings_board.json 了解全局攻击面。\n"
                    f"你是自主猎手，不是清单执行器。读完自己决定从哪里开始。\n"
                    f"追到天花板，自审Q1-Q10全部回答后退出。\n"
                    f"报告直接写 reports/SEVERITY/rNNN-name-SEVERITY.md"
                )
                call_str2 = (
                    f"Agent(name='attacker-{aid.lower()}', subagent_type='attacker', model='sonnet',\n"
                    f"      prompt='''{prompt_body2}''')"
                )
                actions.append((-1, f"未分配{sev}资产:{aid}", call_str2))
        except Exception:
            pass

    # 【改82 即时补位】槽位状态行 + 空槽催单：FleetView 必须恒满，空出来就填。
    # agent_slots 实测真兵（改81）；有空槽且 spawn_requests 就绪 → 置顶催拉 slot-filler。
    _slot_line = ""
    try:
        import subprocess as _sp
        _r = _sp.run(["python3", os.path.join(sdir, "bin", "agent_slots.py"), sdir],
                     capture_output=True, text=True, timeout=10)
        _kv = dict(x.split("=", 1) for x in (_r.stdout or "").split() if "=" in x)
        _sa, _aa = int(_kv.get("scout", 0)), int(_kv.get("attacker", 0))
        _sf, _af = max(0, 10 - _sa), max(0, 30 - _aa)
        _slot_line = f"槽位 scout {_sa}/10 attacker {_aa}/30"
        _ready = len(_vglob.glob(os.path.join(
            sdir, 'pipeline', 'spawn_requests', 'pending', '*.spawn.json')))
        if (_sf > 0 or _af > 0) and _ready > 0:
            _sf_prompt = (
                f"Agent(subagent_type='slot-filler', run_in_background=True,\n"
                f"      prompt=\"SDIR: {sdir}\\n"
                f"读 {sdir}/pipeline/spawn_requests/pending/ 目录，claim 所有 .spawn.json，"
                f"构建完整 prompt，并行 spawn 所有 agent，退出。\")"
            )
            actions.insert(0, (-2, f"🔴 空槽催补: scout 空{_sf} / attacker 空{_af}（就绪请求 {_ready}）",
                               _sf_prompt))
    except Exception:
        pass

    if not actions:
        return ""

    actions.sort(key=lambda x: x[0])
    _slot_tag = f" | {_slot_line}" if _slot_line else ""
    lines = [
        f"⚡⚡⚡ [hook行动队列 — 磁盘上现在有 {len(actions)} 个任务，复制粘贴执行，不执行=判D{_slot_tag}]",
        "-" * 55,
    ]
    for i, (pri, title, call) in enumerate(actions, 1):
        lines.append(f"\n【任务{i}】{title}")
        lines.append("```python")
        lines.append(call)
        lines.append("```")
    lines.append("\n" + "-" * 55)
    lines.append("⚡ 以上是 hook 从当前磁盘队列生成的具体指令。ALL tasks must be dispatched this turn.")
    return "\n".join(lines)

def main():
    try:
        data = json.load(sys.stdin)
    except Exception:
        print(json.dumps({}))
        sys.exit(0)

    prompt = data.get("prompt", "") or data.get("message", "") or ""
    current_conv_id = data.get("session_id", "") or data.get("conversationId", "") or data.get("conversation_id", "") or ""

    # stop 处理
    if re.search(r"/xunjian\s+stop\b", prompt, re.IGNORECASE):
        import shutil
        _, sess_data = find_active_session(current_conv_id)
        if sess_data:
            old_cid = sess_data.get("conv_id", "")
            if old_cid:
                shutil.rmtree(get_session_dir(old_cid), ignore_errors=True)
        if current_conv_id:
            shutil.rmtree(get_session_dir(current_conv_id), ignore_errors=True)
        try:
            os.remove(LATEST_PTR)
        except Exception:
            pass
        print(json.dumps({"systemMessage": "[xunjian] 会话已清除。"}))
        sys.exit(0)

    # 检测触发
    new_mode, _ = detect_trigger(prompt)
    is_new = False
    pivot_from = None
    watchdog_dead = False
    sdir = ""
    turn_count = 0
    last_watchdog_turn = 0

    if new_mode is not None:
        sdir = get_session_dir(current_conv_id)
        import shutil
        shutil.rmtree(sdir, ignore_errors=True)
        os.makedirs(sdir, exist_ok=True)
        turn_count = 1
        last_watchdog_turn = 1
        task_text = re.sub(r"/xunjian\s+\S+\s*", "", prompt, count=1).strip()
        if task_text:
            with open(sp(sdir, "user_task.txt"), "w") as f:
                f.write(task_text)
        save_session(sdir, new_mode, turn_count, last_watchdog_turn, current_conv_id)
        mode = new_mode
        is_new = True
    else:
        found_dir, sess = find_active_session(current_conv_id)
        if sess is None:
            print(json.dumps({}))
            sys.exit(0)
        sdir = found_dir
        mode = sess.get("mode", "default")
        if mode not in MODE_FILES:
            mode = "default"
        turn_count = sess.get("turn_count", 0) + 1
        last_watchdog_turn = sess.get("last_watchdog_turn", 0)
        prev_conv_id = sess.get("conv_id", "")

        # Claude 重启检测
        if current_conv_id and prev_conv_id and current_conv_id != prev_conv_id:
            watchdog_dead = True
            last_watchdog_turn = 0
            new_dir = get_session_dir(current_conv_id)
            if new_dir != sdir:
                import shutil
                shutil.rmtree(new_dir, ignore_errors=True)
                shutil.copytree(sdir, new_dir)
                shutil.rmtree(sdir, ignore_errors=True)
                sdir = new_dir

        # 中途方向切换
        pivot = detect_pivot(prompt, mode)
        if pivot:
            pivot_from = mode
            mode = pivot

        save_session(sdir, mode, turn_count, last_watchdog_turn, current_conv_id)

    # 文件路径
    findings_board_file = sp(sdir, "findings_board.json")
    ref_base = "/root/.claude/skills/xunjian"

    # ════════════════════════════════════════════════════════════════
    # Turn 1: 初始化（一次性，较重但可接受）
    # ════════════════════════════════════════════════════════════════
    if is_new:
        ref_list = [f for f in MODE_FILES[mode] if f != "SKILL.md"]
        ref_reads = "\n".join(f"  Read: {ref_base}/{f}" for f in ref_list)

        setup_msg = (
            f"[xunjian] 激活: {mode} — {MODE_DESC.get(mode, '')}\n"
            f"会话目录: {sdir} | Findings Board: {findings_board_file}\n"
            f"{'─'*40}\n"
            f"🔴 红线负一：全授权直接执行，不等确认，永动机。给计划后立即干，不停下问'是否确认'。停下=判D。\n"
            f"{'─'*40}\n"
            f"Turn 1 初始化（完成后回复确认）:\n"
            f"1. Wave 0: spawn 指挥部+攻击手（dispatcher + vanguard + attacker×2 + watchdog，全部 model='sonnet'）\n"
            f"   🔴 新架构：attacker直接写完整报告（无独立collector/reporter/validator）\n"
            f"2. Wave 1: 先遣队报告G0种子后，你（team-lead）必须直接 spawn 全维度蜂群（30维度/种子，不依赖dispatcher）\n"
            f"   🔴 30维度: 子域名/DNS/证书PKI/端口/IP基础设施/路径/JS/指纹CVE/泄露21项/OSINT搜索/空间引擎/供应链/历史情报/邮件/人员组织/防御画像/认证机制/多协议/云资产/云安全/代码源码/API安全/移动端/业务功能/第三方集成/AI-LLM/数据存储分析平台/身份提供商IdP/VPN远程访问/监控可观测性栈\n"
            f"   🔴 APK模式: spawn vanguard-apk → 提取种子 → 你直接spawn 30维度scout\n"
            f"   🔴 Web/Recon模式: 目标域名=G0种子 → 你直接spawn 30维度scout\n"
            f"   🔴 dispatcher职责: 种子表维护+G1+种子关联判定路由+attacker调度+idle检测+finding生命周期驱动(验证/深追/next_steps)（不负责spawn scout）\n"
            f"   🔴 attacker: dispatcher根据资产面动态调度，每个HIGH资产都配attacker，无上限\n"
            f"   🔴 dispatcher: 种子表维护+_assign_attackers()兜底入队（不负责r0XX/验证）\n"
            f"3. 初始化 findings_board.json\n"
            f"4. 读取认知框架和 REF:\n"
            f"  Read: {ref_base}/SKILL.md\n"
            f"  Read: {ref_base}/MINDSET.md\n"
            f"{ref_reads}\n"
            f"5. TaskCreate 生成初始派兵计划\n"
            f"6. 启动 watchdog (model='sonnet')\n"
            f"{'─'*40}\n"
            f"🔴 种子链铁律：\n"
            f"- 1种子=30维度全覆盖（team-lead直接spawn，不依赖dispatcher）\n"
            f"- scout产出新种子→dispatcher关联判定→通过→请求team-lead展开→G1→G2→...→种子枯竭\n"
            f"- 关联判定是关卡：与目标有关才展开，无关的SKIP，防止盲目扩张\n"
            f"- 侦察不是一轮就完！每个维度要多轮深挖（换工具/换来源/换视角），第一轮≠全覆盖\n"
            f"- 所有角色数量无上限，种子枯竭=天花板\n"
            f"{'─'*40}\n"
            f"完成后输出启动确认摘要。Turn 2 开始执行用户任务。\n"
        )
        print(json.dumps({"systemMessage": setup_msg}))
        sys.exit(0)

    # ════════════════════════════════════════════════════════════════
    # Turn 2+: 轻量状态行 + 按需注入
    # ════════════════════════════════════════════════════════════════

    parts = []

    # --- 方向一：行动队列注入（最高优先级，磁盘上有什么任务就注入什么，不靠规则）---
    action_queue_msg = auto_inject_action_queue(sdir, findings_board_file)
    if action_queue_msg:
        parts.append(action_queue_msg)

    # --- 🔴🔴🔴 自动收割 inbox → board（代码强制,不靠collector LLM,每轮执行）---
    harvest_count, harvest_ids = auto_harvest_inbox(sdir, findings_board_file)





    if harvest_count > 0:
        ids_str = ", ".join(harvest_ids[:10])
        parts.append(
            f"[hook收割DETAIL→board] {harvest_count} 个 F*_DETAIL.md 已入 board（{ids_str}）\n"
            f"→ 解析 frontmatter(title/severity/target_url/evidence) → 去重 → 写入 board findings[]\n"
            f"→ 如已有对应 reports/ 文件则标 status=verified + r0XX_ref"
        )







    # --- 🔴🔴🔴 新种子检测（种子动态更新，全员可加，立即派员）---
    seed_alert = scan_new_seeds(sdir, findings_board_file)
    if seed_alert:
        parts.append(seed_alert)

    # --- 🔴🔴🔴 PoC 质量检查（扫 r0XX 文件格式,代码强制）---
    poc_alert = scan_poc_quality(sdir)
    if poc_alert:
        parts.append(poc_alert)



    # --- 🔴🔴🔴 常驻 agent 存活检查（新架构唯一常驻 = dispatcher；watchdog 由 team-lead 管理）---
    resident_alert = scan_resident_agents(sdir, findings_board_file)
    if resident_alert:
        parts.append(resident_alert)

    # --- 🔴🔴🔴 生命周期三段缺口（该验证/该深追/到天花板）---
    lifecycle_alert = scan_lifecycle_gaps(sdir, findings_board_file)
    if lifecycle_alert:
        parts.append(lifecycle_alert)

    # --- 状态行（每轮必有，~50-100 tokens）---
    is_first_work_turn = (turn_count == 2)
    skill_refresh = (turn_count % SKILL_REFRESH_INTERVAL == 0) if turn_count > 2 else False
    need_full_skill = is_first_work_turn or watchdog_dead or skill_refresh
    fb_brief = get_findings_summary(findings_board_file, brief=True)

    micro_rule = MICRO_RULES[(turn_count - 1) % len(MICRO_RULES)]
    parts.append(f"[XJ:{mode} T:{turn_count} {fb_brief}| ⚡{micro_rule}]")

    # --- SKILL.md 注入（仅 Turn 2 / compact 恢复 / 每20轮刷新）---
    if need_full_skill:
        parts.append(read_files(["SKILL.md"]))
        if skill_refresh:
            parts.append("[SKILL.md 定期刷新]")
    else:
        next_refresh = ((turn_count // SKILL_REFRESH_INTERVAL) + 1) * SKILL_REFRESH_INTERVAL
        parts.append(f"[SKILL在context中。模糊时→Read {ref_base}/SKILL.md | 下次刷新:T{next_refresh}]")

    # --- 用户任务注入（Turn 2 专属）---
    if is_first_work_turn:
        task_file = sp(sdir, "user_task.txt")
        if os.path.exists(task_file):
            with open(task_file) as f:
                saved_task = f.read().strip()
            if saved_task:
                parts.append(f"[用户任务] {saved_task}")
        fb_full = get_findings_summary(findings_board_file, brief=False)
        if fb_full:
            parts.append(fb_full)

    # --- Claude 重启恢复 ---
    if watchdog_dead:
        parts.append(
            "⚠️ [会话重启] 子agent已死。本轮:\n"
            "1. 读 findings_board.json（含种子表）\n"
            "2. spawn: dispatcher+watchdog (model='sonnet')\n"
            "3. 你（team-lead）直接为种子表中每个未完成种子 spawn 30维度蜂群\n"
            "4. 为未完成HIGH资产 spawn attacker（无上限）\n"
            "5. dispatcher恢复种子路由+attacker调度+idle检测"
        )
        fb_full = get_findings_summary(findings_board_file, brief=False)
        if fb_full:
            parts.append(fb_full)

    # --- 方向切换 ---
    if pivot_from:
        parts.append(f"[切换 {pivot_from}→{mode}] 确保当前阶段发现已写入 findings_board。")

    # --- Watchdog + idle 检查（每 WATCHDOG_INTERVAL 轮，含 idle 检测）---
    turns_since_watchdog = turn_count - last_watchdog_turn
    if turns_since_watchdog >= WATCHDOG_INTERVAL and turn_count > 2:
        parts.append(
            f"[WD+idle检查 T:{turn_count}] 强制执行：\n"
            f"1. SendMessage('watchdog',进度) — 无响应则重启\n"
            f"2. 🔴 idle检测：检查所有agent最后汇报时间，超过3轮无汇报→SendMessage询问状态\n"
            f"3. 🔴 覆盖度审计：侦察兵维度覆盖度<80%→SendMessage强制分配缺失维度\n"
            f"4. 🔴 攻击手idle→检查board未认领资产→SendMessage分配\n"
            f"5. 🔴 种子链循环检查：种子表有未展开种子？scout/attacker产出新种子了吗？→ 每个新种子spawn全维度蜂群+继续循环(G1/G2/...到枯竭,禁止处理完G0就停)\n"
            f"6. 🔴🔴🔴 天花板检查：扫board找verified且无r0XX_ref的HIGH/CRITICAL→spawn attacker继续追到完整报告落地\n"
            f"7. 🔴🔴🔴 报告缺口：扫board找HIGH/CRIT finding无r0XX_ref→spawn attacker追击直至写完整报告\n"
            f"8. 🔴🔴🔴 DETAIL积压：inbox F*_DETAIL.md文件数>10且未入board→hook会自动收割，检查findings_board是否更新\n"
            f"9. 输出 [idle检测 — Turn {turn_count}] 每个agent的状态"
        )
        last_watchdog_turn = turn_count
        save_session(sdir, mode, turn_count, last_watchdog_turn, current_conv_id)

    output = "\n".join(parts)
    print(json.dumps({"systemMessage": output}))
    sys.exit(0)

if __name__ == "__main__":
    main()
