#!/usr/bin/env python3
"""claim_with_slotcheck.py — round-58 总闸：flock 内 free_slots+resv 复核后原子认领。

用法: claim_with_slotcheck.py <spawn_json_pending_path>
env : SDIR (必填)
exit: 0=认领成功(pending→processing)  1=拒绝(打印原因)  2=用法错误

口径【改81】:
  active = agent_slots.py 实测真兵数（非 processing 占位）
  resv   = processing/ 内年龄 < 900s 的占位数（claim 后 spawn 尚未反映到 agent_slots 的窗口）
  free   = limit - active - resv（fail-closed，<=0 拒绝）
  scout 迟滞: active >= 9 → scout free=0（防 race 超发，裁定 2026-10-06）
  attacker 硬顶: active >= 30 → free=0
  P0_/critical_bypass 直通豁免：free 检查跳过（AUTHORIZATION CRITICAL 不设上限），仅普通任务 fail-closed。
审计: 每次认领 append {SDIR}/pipeline/audit_guard.log 一行 CLAIM。
"""
import fcntl, glob, json, os, subprocess, sys, time

SCOUT_LIMIT = 10      # 用户令 2026-09-30 / 2026-10-07
ATTACKER_LIMIT = 30   # 用户令 2026-10-07
RESV_AGE = 900        # claim→spawn 窗口(s)
SCOUT_HYST = 9        # 迟滞门槛: active>=9 不放 scout 槽

def main():
    if len(sys.argv) != 2:
        print("usage: claim_with_slotcheck.py <pending_spawn_json>"); return 2
    sdir = os.environ.get("SDIR") or os.environ.get("XJ_SDIR") or ""
    if not sdir:
        print("SDIR env missing"); return 2
    src = os.path.abspath(sys.argv[1])
    if "/pending/" not in src or not src.endswith(".spawn.json"):
        print(f"not a pending spawn json: {src}"); return 2
    if not os.path.exists(src):
        print(f"already gone: {src}"); return 1
    dst = src.replace("/pending/", "/processing/")

    kind = "scout" if os.path.basename(src).startswith("scout_") else "attacker"
    limit = SCOUT_LIMIT if kind == "scout" else ATTACKER_LIMIT

    lockp = os.path.join(sdir, "pipeline", ".claim_slots.lock")
    os.makedirs(os.path.dirname(lockp), exist_ok=True)
    fd = open(lockp, "w")
    try:
        fcntl.flock(fd, fcntl.LOCK_EX)

        # 实测真兵
        r = subprocess.run(["python3", os.path.join(sdir, "bin", "agent_slots.py"), sdir, kind],
                           capture_output=True, text=True, timeout=30)
        try:
            active = int((r.stdout or "0").strip() or 0)
        except ValueError:
            active = int(limit)  # 计数失败 fail-closed

        # resv: processing 内新鲜占位（按同 kind 文件名前缀）
        now = time.time()
        resv = 0
        pdir = os.path.join(sdir, "pipeline", "spawn_requests", "processing")
        for p in glob.glob(os.path.join(pdir, "*.spawn.json")):
            b = os.path.basename(p)
            if kind == "scout" and not b.startswith("scout_"):
                continue
            if kind == "attacker" and b.startswith("scout_"):
                continue
            try:
                if now - os.path.getmtime(p) < RESV_AGE:
                    resv += 1
            except OSError:
                pass

        # critical_bypass 豁免（AUTHORIZATION: CRITICAL/P0_ 追击不设上限）：
        # spawn json 带 critical_bypass=true 或 task_file 指向 P0_ 文件 → free 检查跳过
        critical = False
        try:
            with open(src, "r") as jf:
                sj = json.load(jf)
            tf = os.path.basename(str(sj.get("task_file") or ""))
            critical = bool(sj.get("critical_bypass")) or tf.startswith("P0_")
        except Exception:
            critical = False

        # 改87（watchdog r6 裁定执行化）：attacker 30 闸只约束非豁免兵——
        # active 中 P0_/CRITICAL 豁免兵（agent_slots atk_exempt）不占额度
        exempt = 0
        if kind == "attacker":
            try:
                r2 = subprocess.run(["python3", os.path.join(sdir, "bin", "agent_slots.py"), sdir, "atk_exempt"],
                                    capture_output=True, text=True, timeout=30)
                exempt = int((r2.stdout or "0").strip() or 0)
            except Exception:
                exempt = 0  # 豁免数读不到 → 保守按 0（fail-closed 多计占用）
        active_eff = max(0, active - exempt)
        # resv 中 P0_/critical_bypass 占位同样不占常规额度
        resv_eff = resv
        if kind == "attacker":
            resv_eff = 0
            for pth in glob.glob(os.path.join(pdir, "*.spawn.json")):
                b = os.path.basename(pth)
                if b.startswith("scout_"):
                    continue
                try:
                    if now - os.path.getmtime(pth) >= RESV_AGE:
                        continue
                    sj2 = json.load(open(pth))
                    tf2 = os.path.basename(str(sj2.get("task_file") or ""))
                    if sj2.get("critical_bypass") or tf2.startswith("P0_"):
                        continue
                    resv_eff += 1
                except Exception:
                    resv_eff += 1  # 读不出 → 计入（fail-closed）
        free = limit - active_eff - resv_eff
        if kind == "scout" and active >= SCOUT_HYST:
            free = 0
        if active_eff >= limit:
            free = 0
        if free <= 0:
            if critical:
                # 直通：P0/CRITICAL 不参与数量闸（slot-filler.md L73-79 / AUTHORIZATION 对齐）
                print(f"bypass(critical): {kind} active={active} resv={resv} limit={limit} (P0 直通豁免)")
                _audit(sdir, "CLAIM_BYPASS", src, active, resv, free)
            else:
                print(f"blocked: {kind} active={active} resv={resv} limit={limit} free={free}")
                _audit(sdir, "DENY", src, active, resv, free)
                return 1

        # 原子认领
        os.makedirs(os.path.dirname(dst), exist_ok=True)
        try:
            os.rename(src, dst)
        except FileNotFoundError:
            print("lost race (already claimed)"); return 1
        _audit(sdir, "CLAIM", dst, active, resv, free)
        print(f"claimed -> {dst} (active={active} resv={resv} free={free})")
        return 0
    finally:
        try:
            fcntl.flock(fd, fcntl.LOCK_UN); fd.close()
        except Exception:
            pass

def _audit(sdir, action, path, active, resv, free):
    try:
        ts = time.strftime("%Y-%m-%dT%H:%M:%S")
        line = f"{ts} {action} {os.path.basename(path)} active={active} resv={resv} free={free}\n"
        with open(os.path.join(sdir, "pipeline", "audit_guard.log"), "a") as f:
            f.write(line)
    except Exception:
        pass

if __name__ == "__main__":
    sys.exit(main())
