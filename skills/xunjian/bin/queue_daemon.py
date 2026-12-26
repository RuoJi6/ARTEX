#!/usr/bin/env python3
"""
queue_daemon.py — xunjian per-project queue daemon
每 30 秒大周期扫描（harvest/判死/回收），另有秒级轻巡 _watch_slots（改82，
默认 5s，XJ_SLOT_WATCH）：空槽+有活可派 → 立刻写 slot_free WAL 叫醒
team-lead/dispatcher 即时补位——空槽不等 30s 大周期。改79 默认
（XJ_SESSION_DISPATCH=1）：只做后勤——harvest 收割、_watch_dispatcher 判死、
msg_wal 消息回收、_watch_slots 空槽信号、心跳；不 claim、不 headless spawn、
不做队列超时回收（队列占位回收归 dispatcher P0 孤儿回收，改81）。
显式 XJ_SESSION_DISPATCH=0 的 legacy 模式才扫描唯一队列 chase_queue 并 headless spawn。
每个项目独立一个 daemon 实例（daemon.lock flock 单实例），通过 --sdir 区分。
"""

import os
import sys
import json
import time
import re
import signal
import logging
import argparse
import subprocess
import shutil
import glob
import threading
from datetime import datetime, timezone
from pathlib import Path

# ── 常量 ──────────────────────────────────────────────────────────────────────
SCAN_INTERVAL   = 30        # 扫描间隔（秒）
TASK_TIMEOUT    = 900       # 任务超时（15分钟）→ 从 processing 移回 pending
MAX_WORKERS     = 4         # 最大并发 subprocess 数（🔴 仅 XJ_SESSION_DISPATCH=0 legacy headless 路径消费；改79 会话派兵模式下 daemon 不 spawn，本值不生效——改81 并发=agent_slots 实测，30/10 上限在会话侧）
HEARTBEAT_FILE  = "daemon_heartbeat"
MODEL           = os.environ.get("XJ_MODEL", "mimo-v2.6-flash")  # 【P1-4】XJ_MODEL 可覆盖；默认 mimo-v2.6-flash = 网关 16.163.182.120:3000 无 sonnet-4-6 渠道(503) 的可用模型（仅 legacy headless spawn 用）
# 【改79】派兵权收归会话内 dispatcher（改43/52 架构）：env XJ_SESSION_DISPATCH → daemon 不再
# headless spawn，也不再做队列超时回收（那归 dispatcher P0 孤儿回收，改81）。
# 根因（gem.gov.in 实测）：daemon 的 900s 超时回收按 mtime 判死，会把会话内活跃 attacker 的
# chase 占位打回 pending → dispatcher 重复补发 spawn_requests → 同目标重复兵 + 队列风暴。
# 【P0-1 接线 2026-10-03 grz 实测修复】默认改为 1：新项目冷启动即会话派兵模式，
# 杜绝"开关只写在注释里、xj_init/watchdog 从不注入 → 每个项目都跑 legacy 双路径抢 claim"。
# 显式 XJ_SESSION_DISPATCH=0 才退回旧 headless 模式（仅存量项目考古用）。
SESSION_DISPATCH = os.environ.get("XJ_SESSION_DISPATCH", "1").strip().lower() not in ("0", "false")

# 【改44/P0-2】dispatcher 活僵判据阈值（_watch_dispatcher 双判据用）
BRAIN_DEAD_FUNC_S  = int(os.environ.get("XJ_BRAIN_DEAD_FUNC_S", "600"))   # 职能痕迹停滞阈值（秒）【改48：900→600】
BRAIN_DEAD_WAL_MIN = int(os.environ.get("XJ_BRAIN_DEAD_WAL_MIN", "1"))    # WAL 未 claim 条数阈值
# 【P1-5】msg_wal/*/processing 消息回收阈值（dispatcher.md 承诺的 10min，keepalive=os.utime 续命）
MSG_WAL_REAP_S = int(os.environ.get("XJ_MSG_WAL_REAP_S", "600"))
# 【改85】同一消息最多复活次数：超限转 hold/ 不再自动回 pending——防 handler 卡死时
# 无限重放双跑（2026-10-04 grz 实测 10 分钟内 6 条被 reset 互相踩）
MSG_WAL_REAP_MAX = int(os.environ.get("XJ_MSG_WAL_REAP_MAX", "3"))
# 【改85】chase processing 关单兜底阈值：兵交付后忘 rename 的孤儿占位，
# 超时由 daemon 代关（closed_reason=stale_swept）。正常交付走 attacker.md 退出铁律。
CHASE_STALE_S = int(os.environ.get("XJ_CHASE_STALE_S", "14400"))
# 【改82 即时补位】空槽信号轻巡间隔 + 分轨上限（与会话侧 slot-filler/dispatcher 的
# 10/30 同源——用户令 2026-10-03；此处只用于计算空槽信号，不参与派兵）
SLOT_WATCH_S        = int(os.environ.get("XJ_SLOT_WATCH", "5"))
SCOUT_LIMIT_SLOTS   = int(os.environ.get("XJ_SCOUT_LIMIT", "10"))
ATTACKER_LIMIT_SLOTS = int(os.environ.get("XJ_ATTACKER_LIMIT", "30"))

# 队列优先级（数字越小越高）
QUEUES = [
    ("chase_queue", 5, "attacker"),   # 唯一队列：天花板追击 + 新资产攻击
    # attacker 在同一会话内自主追深链，不需要 next_steps_queue
    # 新资产由 _assign_attackers() 扫 board 直接写入此队列
]

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s [%(levelname)s] %(message)s",
    datefmt="%Y-%m-%d %H:%M:%S"
)
log = logging.getLogger("xj-daemon")


class QueueDaemon:
    def __init__(self, sdir: str, skill_dir: str):
        self.sdir       = Path(sdir)
        self.skill_dir  = Path(skill_dir)
        self.pipeline   = self.sdir / "pipeline"
        self.pid_file   = self.sdir / "daemon.pid"
        self.hb_file    = self.sdir / HEARTBEAT_FILE
        self.running    = True
        self.active_procs: dict[str, subprocess.Popen] = {}   # fid → proc
        self._lock      = threading.Lock()
        self._attacker_ledger: dict[str, str] = {}           # asset_id → task_key
        # 【P0-2】dispatcher 心跳/轮次文件（_watch_dispatcher 双判据读）
        self.dispatcher_hb_file   = self.pipeline / ".dispatcher_heartbeat.json"
        self.dispatcher_round_file = self.pipeline / ".dispatcher_round.json"

        # 🔴 PID 不在此写：main() 在 flock 单实例锁成功后才写（失败实例零污染，
        #    否则双 daemon 并发时后者覆盖前者 pid → watchdog 误判 → 起第三只）。

    # ── 信号处理 ─────────────────────────────────────────────────────────────
    def shutdown(self, *_):
        log.info("shutdown signal received")
        self.running = False
        # 等待所有子进程结束（最多30秒）
        for fid, proc in list(self.active_procs.items()):
            try:
                proc.wait(timeout=30)
            except subprocess.TimeoutExpired:
                proc.kill()
        self.pid_file.unlink(missing_ok=True)
        sys.exit(0)

    # ── 主循环 ───────────────────────────────────────────────────────────────
    def run(self):
        signal.signal(signal.SIGTERM, self.shutdown)
        signal.signal(signal.SIGINT,  self.shutdown)

        log.info(f"scan_interval={SCAN_INTERVAL}s | task_timeout={TASK_TIMEOUT}s | max_workers={MAX_WORKERS}")

        while self.running:
            try:
                self._heartbeat()
                self._reap_finished()
                if not SESSION_DISPATCH:
                    self._reset_timed_out()
                self._harvest_inbox()              # 代码级收割，不依赖 collector LLM
                self._reap_msg_wal()               # 【P1-5】msg_wal processing 超时回收（两种模式都做，文档承诺过的机器防线）
                self._sweep_stale_chases()         # 【改85】chase 漏关单兜底（4h 代关，账面修正）
                self._watch_dispatcher()           # 【P0-2】双判死 → dispatcher_down WAL（两种模式都做，不 respawn 不强杀）
                if not SESSION_DISPATCH:
                    self._scan_all_queues()
                    self._assign_attackers()       # 每条线索自动匹配 attacker
            except Exception as e:
                log.error(f"scan cycle error: {e}", exc_info=True)

            # 【改82 即时补位】大周期 sleep 拆成 1s 切片：空槽信号每 SLOT_WATCH_S(5s)
            # 巡检一次，不等 30s 大周期——兵完成 → 空槽 → WAL 叫醒，链路机器段 ≤5s。
            _slice_end = time.time() + SCAN_INTERVAL
            _next_watch = 0.0
            while self.running and time.time() < _slice_end:
                if time.time() >= _next_watch:
                    try:
                        self._watch_slots()
                    except Exception as e:
                        log.error(f"slot_watch error: {e}")
                    _next_watch = time.time() + SLOT_WATCH_S
                time.sleep(1)

    # ── 心跳 ─────────────────────────────────────────────────────────────────
    def _heartbeat(self):
        ts = datetime.now(timezone.utc).isoformat()
        active = len(self.active_procs)
        self.hb_file.write_text(json.dumps({
            "ts": ts, "pid": os.getpid(),
            "active_workers": active,
            "sdir": str(self.sdir)
        }))

    # ── 收割已完成的子进程 ────────────────────────────────────────────────────
    def _reap_finished(self):
        with self._lock:
            done = [fid for fid, p in self.active_procs.items() if p.poll() is not None]
            for fid in done:
                proc = self.active_procs.pop(fid)
                rc   = proc.returncode
                if rc == 0:
                    log.info(f"worker done | task={fid} | rc=0")
                else:
                    log.warning(f"worker exit non-zero | task={fid} | rc={rc}")
                self._pidfile_for(fid).unlink(missing_ok=True)

    # ── 【改80】worker 存活凭据（跨 daemon 重启可判） ─────────────────────────
    def _pidfile_for(self, key: str) -> Path:
        return self.sdir / "worker_pids" / f"{re.sub(r'[^A-Za-z0-9_.:-]', '_', key)}.json"

    def _worker_alive(self, key: str) -> bool:
        """pid 文件 + /proc 双验：重启後仍能认出在跑的兵，避免重复 claim/spawn。"""
        pf = self._pidfile_for(key)
        try:
            info = json.loads(pf.read_text())
            pid  = int(info["pid"])
        except Exception:
            pf.unlink(missing_ok=True)
            return False
        try:
            cmd = Path(f"/proc/{pid}/cmdline").read_bytes().decode(errors="ignore")
        except Exception:
            pf.unlink(missing_ok=True)
            return False
        task_id = key.split(":", 1)[-1]
        if "claude" not in cmd or task_id not in cmd:
            # pid 被回收给无关进程 → 凭据作废
            pf.unlink(missing_ok=True)
            return False
        return True

    # ── 超时重置：processing → pending ───────────────────────────────────────
    def _reset_timed_out(self):
        for qname, *_ in QUEUES:
            proc_dir = self.pipeline / qname / "processing"
            if not proc_dir.exists():
                continue
            now = time.time()
            for f in proc_dir.glob("*.queue.json"):
                key = f"{qname}:{f.stem}"
                # 【改80】任务仍有活跃 worker 时不回收：claim/rename 保留旧 mtime，
                # 否则 age 永远 >TASK_TIMEOUT，每周期被打回 pending 再次 spawn
                # → 同 key 覆写 → 孤儿进程无限堆积（2026-10-02 cga.gov.tw 风暴根因）。
                with self._lock:
                    proc = self.active_procs.get(key)
                if proc is not None and proc.poll() is None:
                    continue
                if self._worker_alive(key):
                    continue
                # 【改80】dispatcher-p1 占位归 dispatcher 的 P0 回收管，daemon 不与之互踢
                try:
                    if str(json.loads(f.read_text()).get("claimed_by", "")).startswith("dispatcher"):
                        continue
                except Exception:
                    pass
                age = now - f.stat().st_mtime
                if age > TASK_TIMEOUT:
                    dest = self.pipeline / qname / "pending" / f.name
                    shutil.move(str(f), str(dest))
                    log.warning(f"timeout reset | queue={qname} | file={f.name} | age={age:.0f}s")

    # ── 扫描所有队列 ─────────────────────────────────────────────────────────
    def _scan_all_queues(self):
        with self._lock:
            slots = MAX_WORKERS - len(self.active_procs)

        if slots <= 0:
            log.debug(f"worker slots full ({MAX_WORKERS}), skip scan")
            return

        dispatched = 0
        for qname, priority, agent_type in QUEUES:
            if dispatched >= slots:
                break
            pending_dir = self.pipeline / qname / "pending"
            if not pending_dir.exists():
                continue

            tasks = sorted(pending_dir.glob("*.queue.json"),
                           key=lambda f: f.stat().st_mtime)   # FIFO
            for task_file in tasks:
                if dispatched >= slots:
                    break

                # 【改80】同 task 已有活跃 worker（本进程 or 跨重启 pid 憑據）→ 不 claim/spawn
                key = f"{qname}:{task_file.stem}"
                with self._lock:
                    proc = self.active_procs.get(key)
                if proc is not None and proc.poll() is None:
                    continue
                if self._worker_alive(key):
                    continue

                # 尝试 claim（pending → processing）
                claimed = self._claim_task(qname, task_file)
                if not claimed:
                    continue

                task_id = task_file.stem  # e.g. F001
                self._spawn_worker(qname, task_id, claimed, agent_type)
                dispatched += 1

        if dispatched > 0:
            log.info(f"dispatched {dispatched} task(s) this cycle")

    # ── 代码级 inbox 收割（不依赖 collector LLM）────────────────────────────
    def _harvest_inbox(self):
        """
        扫 findings/inbox/*.md（排除 .harvested），解析 frontmatter，
        原子写 board，写 validation_queue/pending，改名 .harvested。
        这是流水线保底机制：collector LLM 停了也不会丢 finding。
        """
        inbox_dir = self.sdir / "findings" / "inbox"
        if not inbox_dir.exists():
            return

        board_path = self.sdir / "findings_board.json"
        if not board_path.exists():
            return

        pending_files = [
            f for f in inbox_dir.glob("*.md")
            if not f.name.endswith(".harvested")
            and not f.name.endswith(".rejected.md")
        ]
        if not pending_files:
            return

        # 读 board（带锁保护）
        try:
            with self._lock:
                board = json.loads(board_path.read_text(encoding="utf-8"))
        except Exception as e:
            log.error(f"harvest: failed to read board: {e}")
            return

        findings = board.setdefault("findings", [])
        existing_titles = {f.get("title", "").strip().lower() for f in findings}

        # 分配下一个 finding ID
        existing_ids = [
            int(re.sub(r"\D", "", f.get("id", "0")) or "0")
            for f in findings
        ]
        next_id = max(existing_ids, default=0) + 1

        harvested_count = 0
        findings_dir = self.sdir / "findings"
        findings_dir.mkdir(exist_ok=True)

        for inbox_file in sorted(pending_files, key=lambda f: f.stat().st_mtime):
            try:
                raw = inbox_file.read_text(encoding="utf-8")
                meta = self._parse_frontmatter(raw)

                title = meta.get("title", inbox_file.stem).strip()
                severity = meta.get("severity", "medium").strip().upper()

                # 禁区拦截：中国大陆/香港/澳门
                target = meta.get("target_url", meta.get("target", ""))
                if self._is_forbidden_zone(target):
                    log.warning(f"harvest: forbidden zone rejected | {inbox_file.name}")
                    inbox_file.rename(inbox_file.with_suffix(".rejected.md"))
                    continue

                # 去重（title 相同视为重复）
                if title.lower() in existing_titles:
                    log.info(f"harvest: dedup skip | {inbox_file.name}")
                    inbox_file.rename(inbox_file.with_suffix(inbox_file.suffix + ".harvested"))
                    continue

                fid = f"F{next_id:03d}"
                next_id += 1
                ts = datetime.now(timezone.utc).isoformat()

                # 【watchdog R16 / team-lead 批准 2026-10-06】frontmatter r0XX_ref 透传
                # （最小改动：DETAIL 若带 `- r0XX_ref: rNNN` 则入库即带号，否则保持 None）
                r0xx = (meta.get("r0XX_ref") or "").strip()
                if not re.fullmatch(r"r\d{3}", r0xx):
                    r0xx = None

                # 写 board entry
                entry = {
                    "id": fid,
                    "title": title,
                    "severity": severity,
                    "status": "unverified",
                    "target_url": target,
                    "target": meta.get("target", ""),
                    "evidence": meta.get("evidence", ""),
                    "description": meta.get("description", ""),
                    "impact": meta.get("impact", ""),
                    "discovered_by": meta.get("discovered_by", "unknown"),
                    "r0XX_ref": r0xx,
                    "report_status": None,
                    "created_at": ts,
                    "harvested_by": "daemon",
                }
                findings.append(entry)
                existing_titles.add(title.lower())

                # 复制 DETAIL 文件到 findings/
                detail_dst = findings_dir / f"{fid}_DETAIL.md"
                if not detail_dst.exists():
                    shutil.copy(str(inbox_file), str(detail_dst))

                # CRITICAL/HIGH → 写 chase_queue/pending
                if severity in ("CRITICAL", "HIGH"):
                    chase_dir = self.pipeline / "chase_queue" / "pending"
                    chase_dir.mkdir(parents=True, exist_ok=True)
                    chase_file = chase_dir / f"{fid}.queue.json"
                    if not chase_file.exists():
                        chase_file.write_text(
                            json.dumps({
                                "finding_id": fid,
                                "severity": severity,
                                "target_url": target,
                                "queued_at": ts,
                                "queued_by": "daemon_harvest",
                            }, ensure_ascii=False, indent=2),
                            encoding="utf-8"
                        )

                # 改名 .harvested（标记已处理）
                inbox_file.rename(inbox_file.with_suffix(inbox_file.suffix + ".harvested"))
                harvested_count += 1
                log.info(f"harvest: {fid} | sev={severity} | {title[:50]}")

            except Exception as e:
                log.error(f"harvest error | {inbox_file.name}: {e}", exc_info=True)

        if harvested_count == 0:
            return

        # 【改79-b】board 入库走事件流（append-only board_events/ + fold 物化），
        # 与唯一写入口 bin/board_add.py 同一语义；直写快照会被下一次 fold 全量冲掉。
        # 技能 bin/ 是项目 bin/ 的单一来源，故从本文件目录 import board_events。
        try:
            sys.path.insert(0, str(self.skill_dir / "bin"))
            import board_events as _be
            for e in findings[-harvested_count:]:
                _be.append_event(str(self.sdir), "finding_upsert", e, actor="daemon-harvest")
            n_ok, n_skip = _be.fold(str(self.sdir), log=lambda m: log.info(m))
            log.info(f"harvest: events folded → board ({n_ok} applied, {n_skip} skipped)")

            # 写 oplog
            oplog = self.sdir / "oplog.md"
            ts_str = datetime.now().strftime("%H:%M")
            with open(oplog, "a", encoding="utf-8") as f:
                f.write(f"[{ts_str}] [daemon-harvest] {harvested_count}条入库(事件流 fold)\n")
        except Exception as e:
            log.error(f"harvest: board write failed: {e}", exc_info=True)

    def _parse_frontmatter(self, text: str) -> dict:
        """解析 markdown frontmatter（- key: value 格式）和正文中的 ## next_steps。"""
        meta = {}
        lines = text.split("\n")

        # 标题行（# 开头）→ title
        for line in lines[:5]:
            if line.startswith("# "):
                meta["title"] = line[2:].strip().split("—")[0].strip().strip("[]")
                break

        # - key: value 格式的 frontmatter
        for line in lines:
            m = re.match(r'^-\s+(\w+):\s*(.+)$', line)
            if m:
                k, v = m.group(1).strip(), m.group(2).strip()
                meta[k] = v

        # YAML 风格围栏 frontmatter（--- 内裸 key: value / **key**: value）
        # 2026-10-14 修复：scout/attacker 写 YAML 头时 severity 回落 medium
        # 导致 F001 critical 被折叠为 MEDIUM（cna.com.tw 实测）
        in_fm = False
        for i, line in enumerate(lines):
            s = line.strip()
            if i == 0 and s == '---':
                in_fm = True
                continue
            if not in_fm:
                continue
            if s in ('---', '...'):
                break
            m2 = re.match(r'^\**(\w+)\**:\s*(.+)$', s)
            if m2:
                k, v = m2.group(1), m2.group(2).strip().strip('"\'')
                if k not in meta:
                    meta[k] = v

        # evidence 块（多行）
        in_evidence = False
        ev_lines = []
        for line in lines:
            if re.match(r'^-\s+evidence:', line):
                in_evidence = True
                continue
            if in_evidence:
                if line.startswith("- ") and not line.startswith("-  "):
                    break
                ev_lines.append(line)
        if ev_lines:
            meta["evidence"] = "\n".join(ev_lines).strip()

        return meta

    def _is_forbidden_zone(self, target: str) -> bool:
        """拦截中国大陆/香港/澳门目标。仅判定 hostname，避免路径/查询值误杀
        （2026-10-10 修复：target_url 路径段含 admin@localhost 被整串子串匹配
        误杀 r353，daemon.log 00:26:16）。"""
        if not target:
            return False
        from urllib.parse import urlsplit
        t = target.lower().strip()
        try:
            if "://" in t:
                host = urlsplit(t).hostname or ""
            else:
                host = urlsplit("//" + t.lstrip("/")).hostname or ""
        except Exception:
            host = ""
        if not host:
            return False
        if host in ("127.0.0.1", "localhost"):
            return True
        for suf in (".cn", ".hk", ".mo"):
            if host.endswith(suf) or (suf + ".") in host:
                return True
        return False




    # ── 每条线索自动匹配 attacker ─────────────────────────────────────────────
    def _assign_attackers(self):
        """
        扫 findings_board.json：每条 status=unverified/verified 且 severity∈(CRITICAL,HIGH,MEDIUM)
        的 finding，若尚未被分配过 attacker，直接 spawn 一个 attacker subprocess。
        ledger 防止重复分配（进程级，重启后从 board assigned_to 字段恢复）。
        同时扫 attack_surface：priority=high/critical 且无 assigned_to 的资产也分配。
        """
        board_path = self.sdir / "findings_board.json"
        if not board_path.exists():
            return

        try:
            board = json.loads(board_path.read_text(encoding="utf-8"))
        except Exception as e:
            log.error(f"assign_attackers: board read error: {e}")
            return

        MAX_TOTAL_ATTACKERS = 8    # 🔴 仅 legacy headless assign_attackers 消费（P2-2 暗门说明：会话派兵模式绕过此处，30 上限在 dispatcher/slot-filler agent_slots 闸）
        target_severities = {"CRITICAL", "HIGH", "MEDIUM"}
        spawned = 0

        with self._lock:
            current_count = len(self.active_procs)

        if current_count >= MAX_TOTAL_ATTACKERS:
            log.debug(f"assign_attackers: at cap ({current_count}/{MAX_TOTAL_ATTACKERS})")
            return

        slots = MAX_TOTAL_ATTACKERS - current_count

        # ── 1. 扫 findings：每条线索一个 attacker ────────────────────────────
        for finding in board.get("findings", []):
            if spawned >= slots:
                break
            fid     = finding.get("id", "")
            sev     = finding.get("severity", "").upper()
            status  = finding.get("status", "")
            target  = finding.get("target_url", finding.get("target", ""))

            if sev not in target_severities:
                continue
            if status in ("ceiling", "exhausted", "false_positive"):
                continue
            if self._is_forbidden_zone(target):
                continue
            if fid in self._attacker_ledger:
                continue
            # 检查 board 中是否已有 assigned_to 记录（daemon 重启后恢复）
            if finding.get("assigned_to"):
                self._attacker_ledger[fid] = finding["assigned_to"]
                continue
            # 【改80】重启防重排：该 finding 已有未完成 auto 任务（board assigned_to
            # 长期为空，重启一次就多排一批重复任务）
            if any((self.pipeline / "chase_queue" / qd).glob(f"{fid}_auto_*.queue.json")
                   for qd in ("pending", "processing")):
                self._attacker_ledger[fid] = "existing_task"
                continue

            ts = int(time.time())
            task_key = f"attacker_finding_{fid}_{ts}"

            payload = {
                "type": "finding_chase",
                "finding_id": fid,
                "severity": sev,
                "target_url": target,
                "title": finding.get("title", ""),
                "description": finding.get("description", ""),
                "evidence": finding.get("evidence", ""),
                "assigned_at": datetime.now(timezone.utc).isoformat(),
            }

            # 写入 chase_queue/pending 作为持久化记录
            chase_dir = self.pipeline / "chase_queue" / "pending"
            chase_dir.mkdir(parents=True, exist_ok=True)
            task_file = chase_dir / f"{fid}_auto_{ts}.queue.json"
            if not task_file.exists():
                task_file.write_text(
                    json.dumps(payload, ensure_ascii=False, indent=2),
                    encoding="utf-8"
                )
                log.info(f"assign_attackers: queued finding attacker | {fid} | sev={sev}")

            self._attacker_ledger[fid] = task_key
            spawned += 1

        # ── 2. 扫 attack_surface：未分配高价值资产 ───────────────────────────
        for asset in board.get("attack_surface", []):
            if spawned >= slots:
                break
            aid      = asset.get("id", "")
            priority = asset.get("priority", "").lower()
            target   = asset.get("ip", asset.get("host", ""))
            port     = asset.get("port", "")

            if priority not in ("high", "critical"):
                continue
            if self._is_forbidden_zone(target):
                continue
            ledger_key = f"asset_{aid}"
            if ledger_key in self._attacker_ledger:
                continue
            if asset.get("assigned_to"):
                self._attacker_ledger[ledger_key] = asset["assigned_to"]
                continue

            ts = int(time.time())
            task_key = f"attacker_asset_{aid}_{ts}"

            payload = {
                "type": "asset_attack",
                "asset_id": aid,
                "target": target,
                "port": port,
                "service": asset.get("service", ""),
                "priority": priority,
                "assigned_at": datetime.now(timezone.utc).isoformat(),
            }

            next_dir = self.pipeline / "chase_queue" / "pending"
            next_dir.mkdir(parents=True, exist_ok=True)
            task_file = next_dir / f"{aid}_auto_{ts}.queue.json"
            if not task_file.exists():
                task_file.write_text(
                    json.dumps(payload, ensure_ascii=False, indent=2),
                    encoding="utf-8"
                )
                log.info(f"assign_attackers: queued asset attacker | {aid} | {target}:{port}")

            self._attacker_ledger[ledger_key] = task_key
            spawned += 1

        if spawned > 0:
            log.info(f"assign_attackers: spawned {spawned} attacker task(s)")

    def _claim_task(self, qname: str, task_file: Path) -> Path | None:
        # 【freeze gate · watchdog 裁定C/D 2026-10-04】headless claim 与会话 spawn 同规格：
        # scout 冻结标记存在即拒 claim 并落日志（标记消失后自然恢复，无需改代码）。
        if qname == "scout_queue" and (self.pipeline / ".scout_freeze.json").exists():
            log.warning(f"claim refused | scout freeze gate | {task_file.name}")
            return None
        proc_dir = self.pipeline / qname / "processing"
        proc_dir.mkdir(parents=True, exist_ok=True)
        dest = proc_dir / task_file.name
        try:
            task_file.rename(dest)
            # 【改80】claim 起算超時時鐘：rename 保留建檔 mtime，不刷新則 age 永遠超標
            os.utime(dest)
            return dest
        except (FileNotFoundError, OSError):
            # 被其他进程抢先 claim（多daemon并发时保护）
            return None

    # ── spawn worker subprocess ───────────────────────────────────────────────
    def _spawn_worker(self, qname: str, task_id: str, task_path: Path, agent_type: str):
        key = f"{qname}:{task_id}"
        with self._lock:
            old = self.active_procs.get(key)
        if old is not None and old.poll() is None:
            # 【改80】同 key 已有活躍 worker：覆寫 dict 會把舊 handle 孤兒化（永不收割）
            log.warning(f"spawn skipped | live worker already runs | task={key}")
            return

        try:
            payload = json.loads(task_path.read_text())
        except Exception as e:
            log.error(f"failed to read task payload | {task_path}: {e}")
            return

        prompt = self._build_prompt(qname, task_id, payload, agent_type, str(task_path))
        agent_md = self.skill_dir / "agents" / f"{agent_type}.md"

        cmd = [
            "claude",
            "--model", MODEL,
            "-p", prompt,
        ]

        # 🔴 worker 日志首行 unrecognized_model 警告 ≠ 死亡（P1-4 实测：4/4 首行警告但 worker 活着干活）。
        # 活性判据只看 bin/agent_slots.py（jsonl mtime），禁止拿日志开头几行判死。
        log_path = self.sdir / "worker_logs" / f"{qname}_{task_id}_{int(time.time())}.log"
        log_path.parent.mkdir(exist_ok=True)

        log.info(f"spawn worker | queue={qname} | task={task_id} | agent={agent_type}")

        proc = subprocess.Popen(
            cmd,
            stdout=open(log_path, "w"),
            stderr=subprocess.STDOUT,
            env={**os.environ, "SDIR": str(self.sdir)},
            start_new_session=True
        )

        with self._lock:
            self.active_procs[f"{qname}:{task_id}"] = proc
        # 【改80】落 pid 憑據：daemon 重啟後仍認得在跑的兵（防重 claim / 重 spawn）
        try:
            pf = self._pidfile_for(f"{qname}:{task_id}")
            pf.parent.mkdir(parents=True, exist_ok=True)
            pf.write_text(json.dumps({"pid": proc.pid, "task": task_id,
                                      "queue": qname, "ts": time.time()}))
        except Exception as e:
            log.warning(f"pidfile write failed | {qname}:{task_id} | {e}")

    # ──【P0-2】dispatcher 生死监控（双判据，从 .bak-yb26 移植并按改79/改81 适配）────
    def _file_age(self, path: Path):
        try:
            return time.time() - path.stat().st_mtime
        except OSError:
            return None

    def _is_g0_complete(self) -> bool:
        return (self.pipeline / "g0_complete.flag").exists()

    def _active_soldiers(self) -> int:
        """改81：真实在跑 scout+attacker（agent_slots.py，FleetView 同源）。
        回退：helper 不可用时退回 processing 占位数（旧行为，仅兜底）。"""
        try:
            r = subprocess.run(
                ["python3", str(self.skill_dir / "bin" / "agent_slots.py"), str(self.sdir)],
                capture_output=True, text=True, timeout=20)
            kv = dict(x.split("=", 1) for x in (r.stdout or "").split() if "=" in x)
            return int(kv.get("scout", 0)) + int(kv.get("attacker", 0))
        except Exception:
            n = 0
            for q in ("scout_queue", "chase_queue"):
                d = self.pipeline / q / "processing"
                if d.exists():
                    n += len(list(d.glob("*.queue.json")))
            return n

    def _dims_pending(self) -> int:
        """【改85】seed_registry 中 status=pending 的维度数（scout 侧真实需求）。
        mtime 缓存：registry 没变不重读，5s 轻巡零额外 IO。"""
        reg_path = self.sdir / "seed_registry.json"
        try:
            mtime = reg_path.stat().st_mtime
        except OSError:
            return 0
        cached = getattr(self, "_dims_cache", None)
        if cached is not None and cached[0] == mtime:
            return cached[1]
        n = 0
        try:
            reg = json.loads(reg_path.read_text())
            for so in reg.get("seeds", {}).values():
                dims = so.get("dimensions") or {}
                n += sum(1 for d in dims.values()
                         if (d.get("status") if isinstance(d, dict) else d) == "pending")
        except Exception:
            n = 0
        self._dims_cache = (mtime, n)
        return n

    def _watch_slots(self):
        """【改82 即时补位】机器级空槽信号：真兵（agent_slots 改81）出现空槽且有活可派
        → 立刻写 slot_free WAL。快路径（spawn_requests 已就绪）→ team-lead 直接拉
        slot-filler 填满；慢路径（队列有货、请求未写）→ dispatcher 立即 claim 写请求。
        pending 里已有 slot_free 未消费时不重发（消费后仍空则下轮重发 = 天然节流）。
        SubagentStop hook 在 skill 目录外（settings 路由），本 skill 改不到——
        daemon 秒级轻巡是 skill 内最快的空槽信号。"""
        if not self._is_g0_complete():
            return
        try:
            r = subprocess.run(
                ["python3", str(self.skill_dir / "bin" / "agent_slots.py"), str(self.sdir)],
                capture_output=True, text=True, timeout=20)
            kv = dict(x.split("=", 1) for x in (r.stdout or "").split() if "=" in x)
            scout_a, attacker_a = int(kv.get("scout", 0)), int(kv.get("attacker", 0))
            # 【改93】信号层与 claim 闸（改87）同口径：豁免兵不占 30 帽
            try:
                r2 = subprocess.run(
                    ["python3", str(self.skill_dir / "bin" / "agent_slots.py"),
                     str(self.sdir), "atk_exempt"],
                    capture_output=True, text=True, timeout=20)
                exempt = int((r2.stdout or "0").strip() or 0)
            except Exception:
                exempt = 0
        except Exception:
            return
        # 【改93（watchdog r18）】scout_free 镜像迟滞（active≥9 → 0，与 claim 闸一致）；
        # attacker_free 按非豁免数 = 30 − (total − exempt)
        scout_free = 0 if scout_a >= SCOUT_LIMIT_SLOTS - 1 else max(0, SCOUT_LIMIT_SLOTS - scout_a)
        attacker_free = max(0, ATTACKER_LIMIT_SLOTS - (attacker_a - exempt))
        if scout_free <= 0 and attacker_free <= 0:
            return  # 满槽，无信号

        spawn_pending = len(glob.glob(str(self.pipeline / "spawn_requests" / "pending" / "*.spawn.json")))
        chase_pending = len(glob.glob(str(self.pipeline / "chase_queue" / "pending" / "*.queue.json")))
        # 【改85】dims 需求永远计入（旧版只在 spawn=0 且 chase=0 时才数 → 只要 chase 有货
        # payload 恒 dims_pending=0，dispatcher 误判"无侦察活"不写 scout 补单——
        # 2026-10-04 grz 实测：seed_registry 实有 637 pending 维度，scout 掉到 2 挂 25 分钟）
        dims_pending = self._dims_pending()
        if spawn_pending == 0 and chase_pending == 0 and dims_pending == 0:
            return  # 空槽但没活，不叫醒任何人

        payload = {
            "msg_type": "slot_free", "from": "daemon",
            "ts": datetime.now(timezone.utc).isoformat(),
            "scout_free": scout_free, "attacker_free": attacker_free,
            "scout_active": scout_a, "attacker_active": attacker_a,
            "spawn_requests_ready": spawn_pending,
            "chase_pending": chase_pending, "dims_pending": dims_pending,
            "action_required": (
                "【改82 即时补位】空槽已出现，FleetView 必须立刻补满："
                "spawn_requests 就绪 → 立刻 Agent(slot-filler, run_in_background=True) "
                "填到满；未就绪 → 当轮立即 P1/P2 claim 写请求（K=min(空槽,pending) 打满）"
                "再拉 slot-filler。补位优先于一切情报工作。"),
        }
        now_ms = int(time.time() * 1000)
        if spawn_pending > 0:
            tl = self.pipeline / "msg_wal" / "team-lead" / "pending"
            tl.mkdir(parents=True, exist_ok=True)
            if not list(tl.glob("slot_free_*.json")):
                (tl / f"slot_free_{now_ms}.json").write_text(
                    json.dumps(payload, ensure_ascii=False))
                log.info(f"[SLOT-FREE→team-lead] 空槽 scout={scout_free} "
                         f"attacker={attacker_free} ready={spawn_pending}")
        if chase_pending > 0 or dims_pending > 0:
            dp = self.pipeline / "msg_wal" / "dispatcher" / "pending"
            dp.mkdir(parents=True, exist_ok=True)
            if not list(dp.glob("slot_free_*.json")):
                (dp / f"slot_free_{now_ms}.json").write_text(
                    json.dumps(payload, ensure_ascii=False))
                log.info(f"[SLOT-FREE→dispatcher] 空槽 scout={scout_free} "
                         f"attacker={attacker_free} chase={chase_pending} dims={dims_pending}")

    def _reap_msg_wal(self):
        """【P1-5】msg_wal/*/processing 超时(默认600s)且无 keepalive(os.utime) → reset 回 pending。
        dispatcher.md 承诺的机器回收，此前全库 0 实现（2026-10-03 grz 实测
        spawn_exec 卡 processing ≥29min 无人收）。两种模式都执行——这与队列 claim 无关。
        【改85】重放计数：同一消息最多复活 MSG_WAL_REAP_MAX(3) 次，超限转 hold/ 不再
        自动回 pending——handler 卡死时无限重放 = 同一任务重复 spawn（幽灵任务双跑）。"""
        base = self.pipeline / "msg_wal"
        if not base.exists():
            return
        now, n, held = time.time(), 0, 0
        for proc_dir in base.glob("*/processing"):
            for f in proc_dir.glob("*.json"):
                try:
                    if now - f.stat().st_mtime < MSG_WAL_REAP_S:
                        continue
                    try:
                        data = json.loads(f.read_text())
                        data["_reap_n"] = int(data.get("_reap_n", 0)) + 1
                    except Exception:
                        data = {"_reap_n": 1}
                    if data["_reap_n"] >= MSG_WAL_REAP_MAX:
                        hold_dir = proc_dir.parent / "hold"
                        hold_dir.mkdir(exist_ok=True)
                        data["_held_reason"] = f"reaped_{data['_reap_n']}_times_no_keepalive"
                        f.write_text(json.dumps(data, ensure_ascii=False))
                        f.rename(hold_dir / f.name)
                        held += 1
                        log.warning(f"[MSG-WAL-REAP] {proc_dir.parent.parent.name}/{f.name} "
                                    f"重放 {data['_reap_n']} 次仍超时 → hold/（不再自动复活，待人工裁决）")
                    else:
                        f.rename(proc_dir.parent / "pending" / f.name)
                        n += 1
                except OSError:
                    pass
        if n:
            log.info(f"[MSG-WAL-REAP] {n} 条 processing 超时 {MSG_WAL_REAP_S}s → reset pending"
                     + (f" | {held} 条超复活上限 → hold/" if held else ""))

    def _sweep_stale_chases(self):
        """【改85】chase 关单兜底（修"交完报告就跑、忘 rename processing→done"）：
        processing 占位超 CHASE_STALE_S(4h) → 代关到 done（closed_reason=stale_swept）。
        占位只做生命周期追踪（改81），并发真数永远看 agent_slots——所以代关不影响并发控制，
        只修账面。正常交付走 attacker.md 退出铁律（自己 rename），本兜底只抓漏关的。"""
        d = self.pipeline / "chase_queue" / "processing"
        done_dir = self.pipeline / "chase_queue" / "done"
        if not d.exists():
            return
        now = time.time()
        swept = 0
        for f in list(d.glob("*.queue.json")):
            try:
                if now - f.stat().st_mtime < CHASE_STALE_S:
                    continue
                try:
                    data = json.loads(f.read_text())
                except Exception:
                    data = {}
                data["closed_reason"] = "stale_swept_by_daemon"
                data["swept_at"] = datetime.now(timezone.utc).isoformat()
                tmp = Path(str(f) + ".tmp")
                tmp.write_text(json.dumps(data, ensure_ascii=False))
                tmp.replace(f)
                f.rename(done_dir / f.name)
                swept += 1
            except OSError:
                continue
        if swept:
            log.info(f"[CHASE-SWEEP] {swept} 条 processing 超 {CHASE_STALE_S}s 未关单 → done (stale_swept)")

    def _watch_dispatcher(self):
        """【改43/P0-2】subagent 模式：dispatcher = team-lead 会话内 subagent，daemon 对它
        只有一个合法动作：双判据判死 → 写 dispatcher_down WAL 叫醒 team-lead。
        🔴 禁止 respawn（headless = 无授权语境，拒战根因回归）、禁止强杀（团灭在途兵）。
        判死①死透：心跳停>120s 且 round 停>600s（改85：300→600，LLM 纯思考轮误判防线）；
        判死②活僵（改44）：五重条件全满足。
        in-flight 判据用改81 真兵数（agent_slots），不是 processing 占位——
        占位泄漏会让判死永远不成立（2026-10-03 grz 实测 191 占位 vs 31 真兵）。"""
        if not self._is_g0_complete():
            return
        now = time.time()
        hb_age = self._file_age(self.dispatcher_hb_file)
        rd_age = self._file_age(self.dispatcher_round_file)

        # 【改45】handoff 空窗豁免：主动交棒的收尾期不是死亡
        if self._dispatcher_handoff():
            return

        down_reason = None
        # 【改85】round 阈值 300→600s：dispatcher 是 LLM，纯思考/生成轮 5min 不碰工具是常态，
        # 300s 线一夜误击穿 13 次（2026-10-04 grz 实测），每次误判都诱发换代/双活。
        # hb≥120 且 round≥600 双停才算死——真死仍然抓得住，误判少一半以上。
        if (hb_age is None or hb_age >= 120) and (rd_age is None or rd_age >= 600):
            down_reason = "heartbeat_timeout_or_never_started"
        elif self._dispatcher_brain_dead(now):
            down_reason = "brain_dead_zombie"
        if down_reason is None:
            return

        tl_pending = self.pipeline / "msg_wal" / "team-lead" / "pending"
        tl_pending.mkdir(parents=True, exist_ok=True)
        wal_path = tl_pending / "dispatcher_down_flag.json"
        if wal_path.exists() and (now - wal_path.stat().st_mtime) < 120:
            return  # 120s 节流

        def _qcnt(q):
            d = self.pipeline / q / "processing"
            return len(list(d.glob("*.queue.json"))) if d.exists() else 0
        scout_ifl, chase_ifl = _qcnt("scout_queue"), _qcnt("chase_queue")
        real_ifl = self._active_soldiers()
        _no_kill = ("🔴 团灭防火墙（改46）：禁止 TaskStop/pkill/kill 旧 dispatcher 本体——"
                    "它是 team-lead 会话内 subagent，名下全部在途 scout/attacker 是它会话内分身，"
                    "杀它 = 在途兵全部陪葬。处置只做两件事：rm 心跳+round 文件 → Agent 拉新代。"
                    "旧代即使诈尸复活也与新代无害并存（占位原子互斥防双派）。")
        wal_path.write_text(json.dumps({
            "type": "dispatcher_down",
            "from": "daemon",
            "reason": down_reason,
            "ts": datetime.now(timezone.utc).isoformat(),
            "hb_age_s": int(hb_age) if hb_age is not None else None,
            "round_age_s": int(rd_age) if rd_age is not None else None,
            "active_soldiers": real_ifl,
            "scout_placeholder": scout_ifl,
            "chase_placeholder": chase_ifl,
            "inflight_note": ("active_soldiers=agent_slots 真兵数（改81，处置参考）；"
                              "placeholder=占位数（只当 claim 活动增长信号，改46 闸用）"),
            "action_required": (
                "🔴 brain_dead 活僵：跳过探活（活僵会回 ACK 诈尸）。直接处置四步："
                "①python3 <sdir>/bin/agent_slots.py <sdir> 实时数真兵 + ls *_queue/processing 数占位增长"
                "——占位比本 flag 快照明显增长 = 已有别路 dispatcher 在派兵，本 flag 过期，只消费不处置；"
                "②pkill -f dispatcher_heartbeat（只杀监控脚本，🔴 不是 dispatcher 本体）"
                "③rm -f 心跳文件和 .dispatcher_round.json "
                "④Agent(subagent_type='dispatcher') 拉新代（会话内 spawn），"
                f"新代 prompt 注明『前任有 {real_ifl} 个真兵在途（agent_slots，改81），"
                "等其交卷即可，占位互斥防重复派兵』。" + _no_kill
                if down_reason == "brain_dead_zombie" else
                "两段式探活确认死后：rm 心跳+round 文件 → Agent(subagent_type='dispatcher') "
                "拉新代（会话内 spawn，非 headless）。在途真兵 "
                f"{real_ifl} 个（run_in_background 独立跑，交卷落盘+WAL，新代会正常消费），"
                "新代 prompt 注明在途兵数。" + _no_kill),
            "sdir": str(self.sdir),
        }, ensure_ascii=False))
        log.warning(f"[DISPATCHER-WATCH] 判死 reason={down_reason} (hb_age={hb_age}, "
                    f"round_age={rd_age}, soldiers={real_ifl}) → WAL 叫醒 team-lead（不 respawn 不强杀）")

    def _dispatcher_handoff(self) -> bool:
        """【改45】交棒空窗豁免：心跳 status=="handoff" 或 round handoff_mode==True。"""
        for f, key in ((self.dispatcher_hb_file, "status"),
                       (self.dispatcher_round_file, "handoff_mode")):
            try:
                d = json.loads(f.read_text())
                if key == "status" and d.get("status") == "handoff":
                    return True
                if key == "handoff_mode" and d.get("handoff_mode") is True:
                    return True
            except Exception:
                pass
        return False

    def _dispatcher_brain_dead(self, now: float) -> bool:
        """【改44】活僵五重条件：① 真兵在途==0（改81 agent_slots，非占位）
        ② 有活可干 ③ WAL 未 claim ≥ BRAIN_DEAD_WAL_MIN ④ 职能痕迹停滞 > BRAIN_DEAD_FUNC_S
        ⑤ g0 完成（外层已 gate）。"""
        if self._active_soldiers() > 0:
            return False
        chase_pend = self.pipeline / "chase_queue" / "pending"
        has_work = chase_pend.exists() and any(chase_pend.glob("*.queue.json"))
        if not has_work:
            try:
                reg = json.loads((self.sdir / "seed_registry.json").read_text())
                has_work = any(
                    (ds.get("status") if isinstance(ds, dict) else ds) == "pending"
                    for so in reg.get("seeds", {}).values()
                    if so.get("recon_status") != "done")
            except Exception:
                pass
        if not has_work:
            return False
        disp_pend = self.pipeline / "msg_wal" / "dispatcher" / "pending"
        wal_n = len(list(disp_pend.glob("*.json"))) if disp_pend.exists() else 0
        if wal_n < BRAIN_DEAD_WAL_MIN:
            return False
        last_act = 0.0
        for sub in ("msg_wal/dispatcher/processing", "msg_wal/dispatcher/done"):
            d = self.pipeline / sub
            if d.exists():
                for f in d.iterdir():
                    try:
                        last_act = max(last_act, f.stat().st_mtime)
                    except OSError:
                        pass
        if last_act == 0.0 or (now - last_act) <= BRAIN_DEAD_FUNC_S:
            return False
        log.warning(f"[DISPATCHER-WATCH] 活僵证据链成立：soldiers=0 | 有活可干 | "
                    f"WAL堆积={wal_n}≥{BRAIN_DEAD_WAL_MIN} | 职能停滞={now - last_act:.0f}s>{BRAIN_DEAD_FUNC_S}s")
        return True

    # ── 构建 agent prompt ─────────────────────────────────────────────────────
    def _build_prompt(self, qname: str, task_id: str, payload: dict,
                      agent_type: str, task_path: str) -> str:

        sdir    = str(self.sdir)
        agent_md = str(self.skill_dir / "agents" / f"{agent_type}.md")

        base = f"""你是 xunjian 系统的 {agent_type} agent。
立即读取角色定义文件: {agent_md}

## 当前任务
队列: {qname}
任务ID: {task_id}
SDIR: {sdir}
任务文件: {task_path}

## 任务载荷
{json.dumps(payload, ensure_ascii=False, indent=2)}

## 执行要求
1. 按角色定义文件的协议完整执行此任务
2. 任务完成后将任务文件从 processing/ 移到 done/：
   mv "{task_path}" "{str(self.sdir)}/pipeline/{qname}/done/{Path(task_path).name}"
3. 执行过程中的所有关键发现写入 {sdir}/oplog.md
4. SDIR={sdir}（所有文件操作均相对此目录）
"""

        # 针对不同队列补充特定指令
        if qname == "chase_queue":
            fid = payload.get("finding_id", task_id)
            target = payload.get("target_url", payload.get("target", ""))
            base += f"""
## 天花板追击任务
Finding ID: {fid}
目标: {target}

⚠️ 你必须追到天花板才能退出。发现 finding ≠ 完成。
完成条件: 走完 L9 梯度 + ≥2轮头脑风暴 + 所有 next_steps executed/blocked
完成后上报（🔴 双通道，P0-3 修复：headless claude -p 会话没有 dispatcher teammate，
SendMessage 会直接失败；磁盘 WAL 才是 headless 唯一可靠通道）：
  A) 写 WAL 文件: {sdir}/pipeline/msg_wal/dispatcher/pending/ceiling_report_{int(time.time()*1000)}.json
     内容: {{"type":"ceiling_report","msg_type":"ceiling_report","from":"<你的agent_type>","finding_id":"{fid}","target":"{target}","sdir":"<SDIR>"}}（json 一行）
  B) 若 SendMessage 可用（会话内 subagent 模式）再发 SendMessage dispatcher 同内容；不可用则只做 A。
"""
        # chase_queue 处理所有攻击任务（包含 asset_attack 和 finding_chase 两种类型）
        # next_steps_queue 已移除：attacker 在同一会话内自主追深链，不写队列
        return base


# ── main ──────────────────────────────────────────────────────────────────────
def main():
    parser = argparse.ArgumentParser(description="xunjian queue daemon")
    parser.add_argument("--sdir",      required=True, help="会话目录（SDIR）")
    parser.add_argument("--skill-dir", required=True, help="xunjian skill 根目录")
    args = parser.parse_args()

    sdir = os.path.abspath(args.sdir)
    if not os.path.isdir(sdir):
        print(f"ERROR: sdir not found: {sdir}", file=sys.stderr)
        sys.exit(1)

    daemon = QueueDaemon(sdir=sdir, skill_dir=args.skill_dir)

    # 【P1-7】单实例 flock：抢不到锁直接退出（双 daemon 并发 = 双份 claim/spawn + pid 互踩）
    import fcntl
    lock_path = os.path.join(sdir, "daemon.lock")
    # a+ 不截断：失败实例不得清空持锁者已写入的内容
    daemon._instance_lock = open(lock_path, "a+")
    try:
        fcntl.flock(daemon._instance_lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except OSError:
        print(f"ERROR: another daemon instance already holds {lock_path} — refusing to start",
              file=sys.stderr)
        sys.exit(1)
    daemon._instance_lock.seek(0)
    daemon._instance_lock.truncate()
    daemon._instance_lock.write(str(os.getpid()))
    daemon._instance_lock.flush()
    # flock 成功后才写 pid —— 失败实例零污染（watchdog.sh 靠 pid 文件判断存活）
    daemon.pid_file.write_text(str(os.getpid()))
    log.info(f"daemon started | sdir={sdir} | pid={os.getpid()} | session_dispatch={int(SESSION_DISPATCH)}")

    daemon.run()


if __name__ == "__main__":
    main()
