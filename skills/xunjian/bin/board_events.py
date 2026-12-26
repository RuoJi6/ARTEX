#!/usr/bin/env python3
"""board_events.py — findings_board 事件溯源核心库（根本修复：board 丢失/毒化/断链）

模型反转：board.json 从"真相"降级为"物化快照"。
真相 = {SDIR}/board_events/ 下的 append-only 事件流。

- 任何写者（LLM agent / daemon / hook / 人工）只能 append_event()：
  一事件一文件，tmp+rename 原子，文件名 ts+random 全局唯一 → 多写者零冲突，无需锁。
- fold() 是唯一物化入口：从 baseline + applied + pending 全量重建 board.json。
  因为总是全量重建，任何进程直写 board.json 都是野写——下一次 fold 自动冲掉，无害。
- fid 在物化时强制规范化：非 ^F\\d{1,3}$ 的毒 fid（时间戳型/自造型）自动映射
  规范短号，alias 表持久化在 board["_fid_alias"]，毒 fid 的后续事件自动路由。
- next_finding_id 每次物化重算 = max(规范号)+1，计数器毒化/丢失绝迹。

目录布局：
  {SDIR}/board_events/pending/    未折叠事件
  {SDIR}/board_events/applied/    已折叠（compaction 时清空）
  {SDIR}/board_events/baseline.json   compaction 基线（完整快照）

CLI（调试/迁移用）:
  board_events.py append --sdir X --type finding_upsert --actor t --payload '<json>'
  board_events.py fold --sdir X
"""
import fcntl
import itertools
import json
import os
import re
import sys
import time

EVENTS_DIRNAME = "board_events"
COMPACTION_N = 500   # applied 超过此数 → 快照写 baseline，清空 applied

# 【改42】补 CEILING 键：attacker 不可达/天花板判定按协议写 severity:CEILING，
# 此前 fold 白名单无此键 → severity 被静默丢弃成空（yb18 实测 22/34 条无级别，
# 面板徽章消失 + 下游对账失明）。定 0 与 INFO 同级：终态记录不参与"级别不降级"
# 竞争，只在条目无级别时兜底落上（elif not entry.severity 分支）。
SEV_RANK = {"CRITICAL": 4, "HIGH": 3, "MEDIUM": 2, "LOW": 1, "INFO": 0,
            "CEILING": 0, "N/A": -1, "CHASE": -1}
STATUS_RANK = {"unverified": 0, "needs_validation": 1, "verified": 2,
               "exploited": 3, "ceiling": 3, "exhausted": 3, "false_positive": -1}
# 【重分类白名单】这些状态不是"置信度降级"，而是对条目**有效性/归属**的再判定，因此不受
# STATUS_RANK 单调门约束。但必须显式带理由字段，留痕防滥用（与 severity 降级闸同一思路）：
# 此前 `update --payload {"status":"out_of_scope"}` 因 out_of_scope 不在 STATUS_RANK 而被
# **静默丢弃且不报错**（langson 项目 R65 实测：撤回 F018/F019 返回 ok 但字段未变）。
# 【watchdog#14 纠正1·2026-10-06 tuidang】同病：verified→unverified（无 r0XX 的凭据欠账降级）
# 此前被单调门静默吞掉——update 返回 ok 但字段不动。unverified/needs_validation 是"凭据补课"
# 的合法目标态，纳入白名单：降级必须带 status_rationale，落 _status_history 留痕（与 severity
# 降级闸同一思路：允许降，但必须显式理由 + 历史记录，防掩盖真发现）。
STATUS_RECLASSIFY = {"out_of_scope": "_status_history",
                     "unverified": "_status_history",
                     "needs_validation": "_status_history"}
NORM_FID = re.compile(r"^F(\d{1,3})$")

SEVERITIES = ("CRITICAL", "HIGH", "MEDIUM", "LOW", "INFO")


def ev_root(sdir):
    return os.path.join(sdir, EVENTS_DIRNAME)


def ev_pending(sdir):
    return os.path.join(ev_root(sdir), "pending")


def ev_applied(sdir):
    return os.path.join(ev_root(sdir), "applied")


def baseline_path(sdir):
    return os.path.join(ev_root(sdir), "baseline.json")


def board_path(sdir):
    return os.path.join(sdir, "findings_board.json")


# ── append：唯一写入口，无锁（文件名唯一 + rename 原子）──────────────────────
_EV_CNTR = itertools.count()


def append_event(sdir, etype, payload, actor="unknown"):
    if not isinstance(payload, dict):
        raise ValueError("payload must be dict")
    d = ev_pending(sdir)
    os.makedirs(d, exist_ok=True)
    actor = re.sub(r"[^A-Za-z0-9_.-]", "_", str(actor))[:40] or "unknown"
    etype = re.sub(r"[^a-z0-9_]", "_", str(etype))[:32] or "evt"
    # 🔴 文件名 = 排序键，决定 fold 顺序（事件时序）。ts_ms → pid → 进程内计数器
    # 三级字典序：同进程内严格单调（计数器），跨进程同毫秒按 pid 分桶稳定。
    # 曾用 random 兜底碰撞 → 同毫秒事件顺序随机 → 毒 fid 分号与同 fid merge 顺序不确定
    # （实测 F-CGIS-001 抢占 F002 号导致两条 finding 随机合并）。
    ts_ms = int(time.time() * 1000)
    name = f"{ts_ms:013d}_{os.getpid() % 100000:05d}_{next(_EV_CNTR) % 1000000:06d}_{actor}_{etype}.json"
    body = {"type": etype, "actor": actor, "ts": time.time(), "payload": payload}
    tmp = os.path.join(d, f".{name}.tmp")
    path = os.path.join(d, name)
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(body, f, ensure_ascii=False)
    os.rename(tmp, path)
    # 【watchdog round-44 纠正1】r0XX_ref 预派即登记：唯一写入口兜底，
    # board_add / daemon-harvest / CLI append 三路写者全覆盖（此前挂 board_add
    # 的 add/update，daemon-harvest 直走 append_event → 漏登）。失败不阻断事件写入。
    # 【格式闸 · wd_r50 correction】r0XX_ref 必须为单号 r{NNN}；
    # 拒收拼接（r159,r191）/幻数，违例整事件拒收（防止坏值进事件流后靠 baseline 复活）
    if isinstance(payload, dict) and payload.get("r0XX_ref"):
        if not re.fullmatch(r"r\d{3}", str(payload["r0XX_ref"])):
            sys.stderr.write("append_event rejected: bad r0XX_ref %r\n" % (payload["r0XX_ref"],))
            return None
    if isinstance(payload, dict) and payload.get("r0XX_ref"):
        _reserve_rref(sdir, payload, actor)
    return path


def _reserve_rref(sdir, payload, actor):
    """r0XX_ref 携带 r{NNN} → 同事务登记 reports/_gap_account.md 预占区。
    号已在账本任意行（状态表/预占区）则跳过。flock 防多写者丢行。"""
    ref = str((payload or {}).get("r0XX_ref") or "")
    if not re.fullmatch(r"r\d{1,4}", ref):
        return
    acct = os.path.join(str(sdir), "reports", "_gap_account.md")
    lock = None
    try:
        lock = open(acct + ".lock", "a+")
        fcntl.flock(lock, fcntl.LOCK_EX)
        with open(acct, encoding="utf-8") as f:
            text = f.read()
        if re.search(r"^\|\s*%s\s*\|" % re.escape(ref), text, re.M):
            return
        ts = time.strftime("%Y-%m-%dT%H:%MZ", time.gmtime())
        # 改89（watchdog r10）：文件系统查重——报告文件已存在则直接记『已落盘』，
        # 杜绝"已落盘号再被登记预占"的撞车前置。
        import glob as _glob
        landed = _glob.glob(os.path.join(str(sdir), "reports", "*", "%s-*.md" % ref))
        if landed:
            row = "| %s | **已落盘** | %s |" % (ref, landed[0])
        else:
            row = "| %s | **预占·append_event** | %s 预派（actor=%s） | 文件落地后出账 |" % (ref, ts, actor)
        marker = "## 收敛曲线"
        if marker not in text:
            text += "\n## 收敛曲线\n"
        text = text.replace(marker, row + "\n\n" + marker, 1)
        with open(acct, "w", encoding="utf-8") as f:
            f.write(text)
    except Exception as e:
        sys.stderr.write("reserve_rref failed for %s: %s\n" % (ref, e))
    finally:
        if lock is not None:
            try:
                fcntl.flock(lock, fcntl.LOCK_UN)
                lock.close()
            except Exception:
                pass


# ── fid 规范化 ────────────────────────────────────────────────────────────────
def _norm_target(t):
    t = str(t or "").lower().split("//")[-1].split("/")[0].split(":")[0].strip()
    return t[4:] if t.startswith("www.") else t


def _findings_list(board):
    fl = board.setdefault("findings", [])
    if isinstance(fl, dict):
        fl = list(fl.values())
        board["findings"] = fl
    return fl


def _next_fno(board):
    used = [int(m.group(1)) for f in _findings_list(board)
            if (m := NORM_FID.match(str(f.get("id", ""))))]
    return (max(used) + 1) if used else 1


def norm_fid(fid, board):
    """毒 fid → 规范 fid。alias 表持久在 board['_fid_alias']，先查表后分配。"""
    f = str(fid or "").strip()
    m = NORM_FID.match(f)
    if m:
        return f
    alias = board.setdefault("_fid_alias", {})
    if f in alias:
        return alias[f]
    canonical = f"F{_next_fno(board):03d}"
    alias[f] = canonical
    return canonical


def _asset_identity(a):
    """attack_surface 条目的归一化身份键：id / asset / endpoint 任一。"""
    for k in ("id", "asset", "endpoint"):
        v = a.get(k)
        if v:
            return _norm_target(v)
    return None


def _apply_asset_upsert(board, p):
    """asset 语义 upsert（asset_upsert 事件与 finding_upsert 畸形归位共用）。

    认领语义（daemon-assign 只带 {id, assigned_to}）：
      - 命中既有条目（id 或归一化 asset/endpoint）→ update 认领；
      - 未命中 → 吸收丢弃（原逻辑 append 只含 assigned_to 的空壳 = yb21 12 条空壳根因）。
    带实体的 payload（asset/endpoint/target）→ 匹配既有或 append 新条目。
    """
    surf = board.setdefault("attack_surface", [])
    pid = str(p.get("id") or "").strip()
    tgt = str(p.get("target") or p.get("asset") or p.get("endpoint") or "").strip()
    p2 = {k: v for k, v in p.items() if v}
    p2.pop("fid", None)
    if not pid and not tgt:
        return True  # 无任何实体身份的占位噪音，吸收丢弃
    tgt_n = _norm_target(tgt) if tgt else None
    for a in surf:
        if pid and str(a.get("id") or "") == pid:
            a.update(p2)
            return True
        if tgt_n and _norm_target(str(a.get("asset") or a.get("endpoint") or "")) == tgt_n:
            a.update(p2)
            return True
    if not tgt:
        return True  # 纯认领未命中既有实体（daemon 重启补写账本），吸收防重派由 chase 占位兜底
    if not p2.get("asset"):
        p2["asset"] = tgt
    surf.append(p2)
    return True


def _apply_asset_delete(board, p):
    """asset_delete 事件：按 id/asset/assigned_to 归一化匹配从 attack_surface 移除
    （数据卫生清理：纯认领空壳只有 assigned_to 可作身份键）。"""
    surf = board.setdefault("attack_surface", [])
    key = str(p.get("id") or p.get("asset") or p.get("endpoint") or "").strip()
    ato = str(p.get("assigned_to") or "").strip()
    if not key and not ato:
        return True
    nk = _norm_target(key) if key else None
    keep = []
    removed = False
    for a in surf:
        aid = _asset_identity(a)
        hit = (nk and (aid == nk or _norm_target(str(a.get("asset") or a.get("endpoint") or "")) == nk)) \
              or (ato and str(a.get("assigned_to") or "") == ato)
        if hit:
            removed = True
            continue
        keep.append(a)
    if removed:
        board["attack_surface"] = keep
    return True


def resolve_fid(board, key, by_target=False):
    """按 fid / alias（/ 归一化 target，仅 by_target=True 时）解析 finding，返回 (fid, entry)。
    by_target 默认关闭：同一 target_url 常有多个不同漏洞 finding，upsert 按 target 匹配
    会把它们误合并成一条。target 匹配只供 r0xx_link（报告无 fid，只能按目标关联）。"""
    fl = _findings_list(board)
    fid = str(key or "").strip()
    if fid:
        for e in fl:
            if str(e.get("id")) == fid:
                return fid, e
        alias = board.get("_fid_alias", {})
        if fid in alias:
            for e in fl:
                if str(e.get("id")) == alias[fid]:
                    return alias[fid], e
    if by_target:
        t = _norm_target(key)
        if t:
            for e in fl:
                if _norm_target(e.get("target_url", e.get("target"))) == t and t:
                    return str(e.get("id")), e
    return None, None


# ── 事件 apply（幂等）────────────────────────────────────────────────────────
def _apply_event(board, ev):
    """单事件折叠进 board。返回 True=已应用 / False=畸形跳过。"""
    t = ev.get("type")
    p = ev.get("payload")
    if not isinstance(p, dict):
        return False
    try:
        if t == "finding_upsert":
            # 【kind 分流·team-lead 19:28】dispatcher 曾用 finding_upsert 写 11 条
            # kind=scout_registry 事件（F001–F011 假 finding，2026-10-06 tuidang 实测）。
            # fold 时归位到 scout_registry[]，不再落 findings[]。
            if str(p.get("kind") or "") == "scout_registry":
                return _apply_event(board, {**ev, "type": "scout_registry_upsert"})
            # 【schema 归位】scout/attacker 误把 attack_surface 型 payload（无 title，
            # 以 asset/endpoint/asset_url 描述资产）当 finding 提交 → 重路由到 attack_surface，
            # 防止 findings[] 出现无 title 残缺条目（yb21 实测 scout-passive-dns 等 99 条残缺）。
            if not (p.get("title") or "").strip() and (p.get("asset") or p.get("endpoint") or p.get("asset_url")):
                return _apply_asset_upsert(board, p)
            fid, entry = resolve_fid(board, p.get("fid") or p.get("id"))
            if entry is None:
                fid = norm_fid(p.get("fid") or p.get("id"), board)
                entry = {"id": fid}
                _findings_list(board).append(entry)
                entry["created_at"] = ev.get("ts")
            new_sev = str(p.get("severity", "")).upper()
            if new_sev in SEV_RANK and new_sev not in ("N/A", "CHASE"):
                cur_sev = str(entry.get("severity", "")).upper()
                # 【降级闸】默认只升不降。确需降级必须带显式理由字段，否则静默降级 = 掩盖真 CRITICAL。
                # 实测漏洞：先 field_delete 移除 severity 键，再 upsert 低级别 → 命中旧
                # `elif not entry.get("severity")` 分支落地 → 护栏被完全绕过（F023 CRITICAL→LOW、
                # F010 CRITICAL→INFO 均由此产生）。现降级须显式声明 + 留痕。
                rationale = str(p.get("severity_downgrade_rationale") or "").strip()
                cur_rank = SEV_RANK.get(cur_sev, 0)
                new_rank = SEV_RANK.get(new_sev, 0)
                if not cur_sev:
                    entry["severity"] = new_sev
                elif new_rank > cur_rank:
                    entry["severity"] = new_sev
                elif new_rank < cur_rank and rationale:
                    entry["severity"] = new_sev
                    entry.setdefault("_severity_history", []).append(
                        {"from": cur_sev, "to": new_sev, "rationale": rationale,
                         "actor": ev.get("actor"), "ts": ev.get("ts")})
            new_st = str(p.get("status", "")).lower()
            cur_st = str(entry.get("status", "")).lower()
            reason = str(p.get("status_rationale") or p.get("rationale") or "").strip()
            if new_st in STATUS_RECLASSIFY and reason:
                entry.setdefault(STATUS_RECLASSIFY[new_st], []).append(
                    {"from": cur_st, "to": new_st, "rationale": reason,
                     "actor": ev.get("actor"), "ts": ev.get("ts")})
                entry["status"] = new_st
            elif new_st in STATUS_RANK and STATUS_RANK[new_st] >= STATUS_RANK.get(cur_st, 0):
                entry["status"] = new_st
            for k, v in p.items():
                # severity/status 由上方护栏独占管理（不降级），普通字段循环不得绕过
                if k in ("fid", "id", "severity", "status") or not v or str(k).startswith("__"):
                    continue
                # 【ref 闸 · wd_r42 correction】upsert 只允许首次写入 r0XX_ref；
                # 已占用 ref 的变更必须走 r0xx_link 专用事件（防 last-writer-wins 竞态覆写，
                # 实例：F169 r204 被 attacker 陈旧快照 r187 覆写，wd_r40）
                if k == "r0XX_ref" and entry.get("r0XX_ref") and str(entry["r0XX_ref"]) != str(v):
                    continue
                entry[k] = v
            entry["updated_at"] = ev.get("ts")
            return True
        if t == "finding_status":
            fid, entry = resolve_fid(board, p.get("fid"))
            if entry is None:
                return False
            st = str(p.get("status", "")).lower()
            cur_st = str(entry.get("status", "")).lower()
            reason = str(p.get("status_rationale") or p.get("rationale") or "").strip()
            if st in STATUS_RECLASSIFY and reason:
                entry.setdefault(STATUS_RECLASSIFY[st], []).append(
                    {"from": cur_st, "to": st, "rationale": reason,
                     "actor": ev.get("actor"), "ts": ev.get("ts")})
                entry["status"] = st
                entry["updated_at"] = ev.get("ts")
            elif st in STATUS_RANK and STATUS_RANK[st] >= STATUS_RANK.get(cur_st, 0):
                entry["status"] = st
                entry["updated_at"] = ev.get("ts")
            return True
        if t == "r0xx_link":
            fid, entry = resolve_fid(board, p.get("fid") or p.get("target"), by_target=True)
            if entry is None:
                return False
            entry["r0XX_ref"] = p.get("r0XX_ref")
            entry["updated_at"] = ev.get("ts")
            return True
        if t == "assign":
            fid, entry = resolve_fid(board, p.get("fid") or p.get("target"))
            if entry is None:
                return False
            entry["assigned_to"] = p.get("assigned_to")
            return True
        if t == "fid_alias":
            alias = board.setdefault("_fid_alias", {})
            alias[str(p.get("alias", ""))] = norm_fid(p.get("canonical"), board)
            return True
        if t == "fid_rename":
            old_id = str(p.get("old_id", "")).strip()
            new_id = str(p.get("new_id", "")).strip()
            if not NORM_FID.match(new_id):
                return False
            fl = _findings_list(board)
            used = {str(e.get("id")) for e in fl}
            if new_id in used and new_id != old_id:
                return False
            hit = None
            for e in fl:
                if str(e.get("id")) == old_id or board.get("_fid_alias", {}).get(old_id) == str(e.get("id")):
                    if p.get("by") and e.get("discovered_by") != p.get("by"):
                        continue
                    hit = e
                    break
            if hit is None:
                return False
            hit["id"] = new_id
            hit["rename_note"] = (str(p.get("note", "")) or f"原{old_id}重编号") + f" @ {ev.get('ts')}"
            board.setdefault("_fid_alias", {})[old_id] = new_id
            return True
        if t == "field_delete":
            fid, entry = resolve_fid(board, p.get("fid"))
            if entry is None:
                return False
            # 受保护字段不得经 field_delete 移除：删键 + 低级别 upsert = 绕过降级闸的静默降级后门。
            # severity/status 的变更只能走 finding_upsert 的护栏分支（降级须带理由）。
            protected = {"id", "fid", "severity", "status"}
            for k in (p.get("fields") or []):
                k = str(k)
                if k in protected:
                    continue
                entry.pop(k, None)
            entry["updated_at"] = ev.get("ts")
            return True
        if t == "delete":
            fid, entry = resolve_fid(board, p.get("fid"))
            if entry is None:
                return False
            # 【delete 守卫 · wd_r50 correction】by 必填（null by 拒绝）且须等于 discovered_by
            # 根因：by=null 绕过所有权检查，attacker-chongluadao2 曾借此删 daemon-harvest 的 F268/F270
            # wd_r52 追加：by=='unknown' 一律拒绝——unknown 归属条目须先补归因才可删除
            if not p.get("by") or p.get("by") == "unknown":
                return False
            if entry.get("discovered_by") and entry.get("discovered_by") != p.get("by"):
                return False
            board["findings"] = [e for e in _findings_list(board) if e is not entry]
            entry["rename_note"] = (str(entry.get("rename_note", "")) + " → " if entry.get("rename_note") else "") \
                + f"已删除 @ {ev.get('ts')}"
            board.setdefault("deleted", []).append(entry)
            return True
        if t == "asset_upsert":
            return _apply_asset_upsert(board, p)
        if t == "asset_delete":
            return _apply_asset_delete(board, p)
        if t == "chain_upsert":
            cid = p.get("id")
            if not cid:
                return False
            chains = board.setdefault("chains", [])
            for i, c in enumerate(chains):
                if c.get("id") == cid:
                    chains[i] = p
                    return True
            chains.append(p)
            return True
        if t == "scout_registry_upsert":
            reg = board.setdefault("scout_registry", [])
            sid = str(p.get("id") or "").strip()
            if not sid:
                return False
            entry = {k: v for k, v in p.items() if v is not None}
            for i, e in enumerate(reg):
                if str(e.get("id")) == sid:
                    reg[i] = {**e, **entry}
                    return True
            reg.append(entry)
            return True
        if t == "seed_upsert":
            # 改88：board.seeds 镜像 seed_registry（watchdog r8 连报 7 轮 board.seeds=0）
            sd = p.get("value") or p.get("seed")
            if not sd:
                return False
            seeds = board.setdefault("seeds", [])
            entry = {k: v for k, v in p.items() if v is not None}
            for i, s in enumerate(seeds):
                if str(s.get("value") or s.get("seed")) == str(sd):
                    seeds[i] = {**s, **entry}
                    return True
            seeds.append(entry)
            return True
        if t == "meta_upsert":
            m = board.setdefault("meta", {})
            if not isinstance(m, dict):
                board["meta"] = m = {}
            for k, v in p.items():
                if k and not str(k).startswith("__"):
                    m[k] = v
            return True
        if t == "scout_registry_delete":
            reg = board.setdefault("scout_registry", [])
            sid = str(p.get("id") or "").strip()
            board["scout_registry"] = [e for e in reg if str(e.get("id")) != sid]
            return True
        return False
    except Exception:
        return False


def _skeleton():
    return {"meta": {}, "findings": [], "attack_surface": [], "seeds": [],
            "chains": [], "_fid_alias": {}, "next_finding_id": 1,
            "scout_registry": []}


# ── fold：唯一物化入口（.fold.lock 串行，全量重建 → 野写自愈）─────────────────
def _infer_kind(entry):
    """kind 缺省推断（watchdog#13 纠正2·2026-10-06 tuidang）：裸 kind 落板根修。
    status=ceiling → ceiling；勘误/隧道伪影类 → intel_correction；CVE/RCE 等漏洞词 → vuln；
    天花板字面 → ceiling；其余默认 recon。只在 kind 为空时兜底，显式 kind 永不覆盖。"""
    st = str(entry.get("status") or "").lower()
    if st == "ceiling":
        return "ceiling"
    blob = " ".join(str(entry.get(k) or "") for k in
                    ("title", "note", "evidence", "dimension", "summary", "target")).lower()
    if any(w in blob for w in ("勘误", "撤销", "误报", "假象", "隧道", "伪影",
                               "correction", "revoke")):
        return "intel_correction"
    if any(w in blob for w in ("cve-", "rce", "sqli", "注入", "xss", "csrf", "ssrf",
                               "越权", "未授权", "未认证", "漏洞", "exploit", "bypass",
                               "bfla", "bola", "idor", "命令执行", "代码执行",
                               "反序列化", "泄露", "暴露", "disclosure")):
        return "vuln"
    if any(w in blob for w in ("天花板", "ceiling")):
        return "ceiling"
    return "recon"


def settle_gap_rows(sdir, log=None):
    """改91（watchdog r13）：预占行自动出账——glob 命中 reports/*/rNNN-*.md 即改已落盘。
    与改89 同判据；fold 每轮收尾调用，消灭『文件在、行仍预占』积压循环。flock 防并发。"""
    acct = os.path.join(str(sdir), "reports", "_gap_account.md")
    if not os.path.exists(acct):
        return 0
    import glob as _glob
    lock = None
    n = 0
    try:
        lock = open(acct + ".lock", "a+")
        fcntl.flock(lock, fcntl.LOCK_EX)
        with open(acct, encoding="utf-8") as f:
            text = f.read()
        orig = text

        def _sub(m):
            nonlocal n
            ref = m.group(1)
            landed = _glob.glob(os.path.join(str(sdir), "reports", "*", "%s-*.md" % ref))
            if landed:
                n += 1
                return "| %s | **已落盘** | %s |" % (ref, landed[0])
            return m.group(0)

        text = re.sub(r"^\|\s*(r\d{1,4})\s*\|\s*\*\*预占[^|]*\|.*$", _sub, text, flags=re.M)
        if text != orig:
            with open(acct, "w", encoding="utf-8") as f:
                f.write(text)
            if log:
                log(f"[BOARD-EV] gap settle: {n} 预占行出账为已落盘")
    except Exception as e:
        sys.stderr.write("settle_gap_rows failed: %s\n" % e)
    finally:
        if lock is not None:
            try:
                fcntl.flock(lock, fcntl.LOCK_UN)
                lock.close()
            except Exception:
                pass
    return n


def dedup_reports(sdir, log=None):
    """改92（watchdog r14 写入侧兜底）：同号多文件自动隔离。
    只处理台账行已有『已落盘』且带路径的号：非行指向文件移入 reports/_quarantine/。
    行无文件落盘的号不动（避免误伤 in-flight）。"""
    acct = os.path.join(str(sdir), "reports", "_gap_account.md")
    if not os.path.exists(acct):
        return 0
    import glob as _glob
    import shutil as _shutil
    lock = None
    n = 0
    try:
        with open(acct, encoding="utf-8") as f:
            text = f.read()
        rows = {}
        for m in re.finditer(r"^\|\s*(r\d{1,4})\s*\|\s*\*\*已落盘\*\*\s*\|\s*([^|\n]+?)\s*\|", text, re.M):
            rows[m.group(1)] = m.group(2).strip()
        if not rows:
            return 0
        qdir = os.path.join(str(sdir), "reports", "_quarantine")
        lock = open(acct + ".lock", "a+")
        fcntl.flock(lock, fcntl.LOCK_EX)
        for ref, rowpath in rows.items():
            files = _glob.glob(os.path.join(str(sdir), "reports", "*", "%s-*.md" % ref))
            files = [f for f in files if "_quarantine" not in f]
            if len(files) < 2:
                continue
            keep = None
            if rowpath:
                cand = [f for f in files if rowpath in f or f.endswith(rowpath)]
                if cand:
                    keep = cand[0]
            if keep is None:
                keep = max(files, key=lambda p: os.path.getsize(p))
            os.makedirs(qdir, exist_ok=True)
            for f in files:
                if f == keep:
                    continue
                _shutil.move(f, os.path.join(qdir, os.path.basename(f)))
                n += 1
                if log:
                    log(f"[BOARD-EV] dedup: {os.path.basename(f)} → _quarantine (keep={os.path.basename(keep)})")
    except Exception as e:
        sys.stderr.write("dedup_reports failed: %s\n" % e)
    finally:
        if lock is not None:
            try:
                fcntl.flock(lock, fcntl.LOCK_UN); lock.close()
            except Exception:
                pass
    return n


def fold(sdir, log=None):
    """折叠事件流重建 board.json。返回 (n_events, n_skipped)。
    总是从 baseline+applied+pending 全量重建：任何对 board.json 的直写都被冲掉。"""
    root = ev_root(sdir)
    os.makedirs(ev_pending(sdir), exist_ok=True)
    os.makedirs(ev_applied(sdir), exist_ok=True)
    lockf = open(os.path.join(root, ".fold.lock"), "a+")
    fcntl.flock(lockf, fcntl.LOCK_EX)
    try:
        board = None
        try:
            with open(baseline_path(sdir), encoding="utf-8") as f:
                board = json.load(f)
        except Exception:
            board = None
        if not isinstance(board, dict):
            board = _skeleton()
        board.setdefault("findings", [])
        board.setdefault("_fid_alias", {})

        files = sorted(os.listdir(ev_applied(sdir))) + sorted(os.listdir(ev_pending(sdir)))
        files = [f for f in files if f.endswith(".json")]
        n_ok = n_skip = 0
        for fn in files:
            src_dir = ev_applied(sdir) if os.path.exists(
                os.path.join(ev_applied(sdir), fn)) else ev_pending(sdir)
            try:
                with open(os.path.join(src_dir, fn), encoding="utf-8") as f:
                    ev = json.load(f)
                if _apply_event(board, ev):
                    n_ok += 1
                else:
                    n_skip += 1
            except Exception:
                n_skip += 1

        # 【kind 终扫·watchdog#13 纠正2】事件回放后补裸 kind：
        # baseline-only 条目（compaction 已清其事件）也在此兜底 → 存量+增量一次根修。
        n_kind = 0
        for entry in board.get("findings") or []:
            if isinstance(entry, dict) and not str(entry.get("kind") or "").strip():
                entry["kind"] = _infer_kind(entry)
                n_kind += 1
        if log and n_kind:
            log(f"[BOARD-EV] kind 缺省推断补 {n_kind} 条")

        board["next_finding_id"] = _next_fno(board)
        bp = board_path(sdir)
        tmp = bp + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(board, f, ensure_ascii=False, indent=1)
        os.rename(tmp, bp)

        # pending → applied
        for fn in os.listdir(ev_pending(sdir)):
            if fn.endswith(".json"):
                try:
                    os.rename(os.path.join(ev_pending(sdir), fn),
                              os.path.join(ev_applied(sdir), fn))
                except OSError:
                    pass

        # compaction
        applied_n = len([f for f in os.listdir(ev_applied(sdir)) if f.endswith(".json")])
        if applied_n > COMPACTION_N:
            with open(baseline_path(sdir) + ".tmp", "w", encoding="utf-8") as f:
                json.dump(board, f, ensure_ascii=False, indent=1)
            os.rename(baseline_path(sdir) + ".tmp", baseline_path(sdir))
            for fn in os.listdir(ev_applied(sdir)):
                if fn.endswith(".json"):
                    os.unlink(os.path.join(ev_applied(sdir), fn))
            if log:
                log(f"[BOARD-EV] compaction: baseline 快照写入, {applied_n} 事件归档清除")
        # 改91：fold 收尾自动出账预占行（文件已落地 → 已落盘）
        try:
            settle_gap_rows(sdir, log=log)
        except Exception:
            pass
        # 改92：同号重复文件自动隔离（写入侧兜底，台账指向件保留）
        try:
            dedup_reports(sdir, log=log)
        except Exception:
            pass
        return n_ok, n_skip
    finally:
        fcntl.flock(lockf, fcntl.LOCK_UN)
        lockf.close()


def pending_count(sdir):
    d = ev_pending(sdir)
    return len([f for f in os.listdir(d) if f.endswith(".json")]) if os.path.isdir(d) else 0


# ── CLI ──────────────────────────────────────────────────────────────────────
def main():
    import argparse
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(dest="cmd", required=True)
    pa = sub.add_parser("append")
    pa.add_argument("--sdir", required=True)
    pa.add_argument("--type", required=True)
    pa.add_argument("--actor", default="cli")
    pa.add_argument("--payload", required=True)
    pf = sub.add_parser("fold")
    pf.add_argument("--sdir", required=True)
    args = ap.parse_args()
    if args.cmd == "append":
        p = append_event(args.sdir, args.type, json.loads(args.payload), args.actor)
        print(p)
    else:
        print(fold(args.sdir, log=lambda m: print(m)))


if __name__ == "__main__":
    main()
