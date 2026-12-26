#!/usr/bin/env python3
"""seed_register_cli.py — 机器级种子注册 CLI（flock + tmp + os.replace 原子写）

用法:
  seed_register_cli.py register <value> <seed_type> <generation> <source> [evidence]
  seed_register_cli.py register --approved <value> <seed_type> <generation> <source> [evidence]
     # 对已在表内的种子，--approved 为幂等「补批准」：保留既有维度进度，只补 approved 字段
     # （用于处置改77 存量闸门停派的 G1+ 无 approved 种子）
  seed_register_cli.py mark_done <value> <dimension> <scout>
  seed_register_cli.py mark_skip <value> <dimension> <reason>
  seed_register_cli.py close_seed <value> <reason>   # 整颗种子收口(死主机)
  seed_register_cli.py get <value>            # 返回种子 JSON（调试用）

输出: register/mark_done -> 'true'/'false'

【改77 裂变闸门】G1+ 种子默认拒绝注册（侦察为打击服务：G0 全维度是唯一主战场，
发现物一律走 chase_queue 派 attacker，扩面唯一出口 = dispatcher 审批 --approved）。
环境变量 SEED_FISSION=on 可回退老的全自动裂变行为（回退开关，默认闸门生效）。
"""
import fcntl, json, os, re, sys, time

SDIR = os.environ.get("XJ_SDIR", "")
if not SDIR:
    # 从脚本位置推导: <sdir>/bin/seed_register_cli.py
    SDIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
REG = os.path.join(SDIR, "seed_registry.json")
LOCK = os.path.join(SDIR, ".seed_registry.lock")

DOMAIN_DIMS = [
    # 域名/网络层
    'dns','cert','ip-infra','space-engine','portscan',
    # Web层
    'paths','js','fingerprint','leaks','code',
    # 情报层
    'osint-dorks','history','defense','supply','people','email','auth',
    # API/协议层
    'api','api-versions','mobile','protocols','api-security','vhost','subdomain',
    # 云/基础设施层
    'cloud','container-k8s','cicd','monitoring','database','vpn-access','iot-scada','attack-path',
    # 新兴攻击面
    'ai-llm','data-platform','idp-directory','saas-collab','iac-config',
    'feature-flag','service-mesh','serverless','cdn-config','dns-attack',
    'ssl-tls','passive-dns','http-headers',
    # 扩展侦察维度（与 queue_daemon SCOUT_DIMENSIONS 对齐，注册即全 55 维）
    'breach-intel','graphql-introspect','wayback-deep','bgp-routing','github-actions',
    'device-flow','http-hpp','mass-assignment','websocket-deep','jwt-confusion',
]


def _read():
    if not os.path.exists(REG):
        return {"seeds": {}, "skipped": [], "stats": {"total": 0, "done": 0, "in_progress": 0, "pending": 0}}
    with open(REG) as f:
        return json.load(f)

def _write(data):
    os.makedirs(os.path.dirname(REG), exist_ok=True)
    tmp = REG + ".tmp"
    with open(tmp, "w") as f:
        json.dump(data, f, ensure_ascii=False, indent=2)
    os.replace(tmp, REG)

def _lock():
    fd = open(LOCK, "w")
    fcntl.flock(fd, fcntl.LOCK_EX)
    return fd

def _recalc(data):
    seeds = data.setdefault("seeds", {})
    total = done = inprog = pending = 0
    for s in seeds.values():
        total += 1
        dims = s.get("dimensions", {})
        if s.get("recon_status") == "done":
            done += 1
        else:
            sts = [d.get("status") for d in dims.values() if isinstance(d, dict)]
            if sts and all(x == "done" for x in sts):
                done += 1
            elif any(x == "in_progress" for x in sts):
                inprog += 1
            else:
                pending += 1
    data["stats"] = {"total": total, "done": done, "in_progress": inprog, "pending": pending}

def do_register(value, seed_type, generation, source, evidence="", approved=False):
    fd = _lock()
    try:
        # 【改77 裂变闸门】G1+ 默认拒绝。判据：generation 形如 G<数字>，>=1 即拦；
        # 解析失败按 G1 保守拦截。G0 一律放行（APK 模式 vanguard 提取的种子同为 G0）。
        # dispatcher 审批通过的升级种子带 --approved 放行，registry 中标记 approved=true。
        if os.environ.get("SEED_FISSION", "") != "on" and not approved:
            m = re.match(r"^G(\d+)$", str(generation).strip().upper())
            gen = int(m.group(1)) if m else 1
            if gen >= 1:
                print("false")
                print(f"rejected: generation {generation} blocked by seed-fission gate "
                      f"(discovery goes to chase_queue; new seeds need dispatcher approval: "
                      f"seed_register_cli.py register --approved ...)", file=sys.stderr)
                return 1
        data = _read()
        seeds = data.setdefault("seeds", {})
        ts = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        if value in seeds:
            # 已存在: 更新来源信息, 保持既有维度状态（幂等）
            old = seeds[value]
            if source and source not in str(old.get("sources", [])):
                old.setdefault("sources", []).append(source)
            old["last_seen_at"] = ts
            if evidence:
                old.setdefault("evidence_chain", []).append({"evidence": evidence, "at": ts, "by": source})
            # 【改77 存量闸门配套】补批准通道：改77 上线前写入或手写旁路产生的 G1+
            # 种子已在表内且可能有部分维度进度，daemon 存量闸门会停派它们。dispatcher
            # 审批通过后走本分支补 approved（幂等：不重建 dimensions、不丢进度）。
            if approved and not old.get("approved"):
                old["approved"] = True
                old["approved_at"] = ts
                old["approved_by"] = source or "dispatcher"
            seeds[value] = old
        else:
            seed = {
                "id": "S" + str(int(time.time() * 1000)),
                "seed": value, "value": value,
                "seed_type": seed_type,
                "generation": generation,
                "approved": bool(approved),
                "recon_status": "pending",
                "dimensions": {d: {"status": "pending", "scout": None} for d in DOMAIN_DIMS},
                "added_at": ts,
                "source": source,
                "sources": [source] if source else [],
                "evidence_chain": [{"evidence": evidence, "at": ts, "by": source}] if evidence else [],
            }
            # 审批痕迹与「补批准」分支同款字段：审计时要能回答"谁批的、何时批的"
            if approved:
                seed["approved_at"] = ts
                seed["approved_by"] = source or "dispatcher"
            seeds[value] = seed
        _recalc(data)
        _write(data)
        print("true")
        return 0
    finally:
        fcntl.flock(fd, fcntl.LOCK_UN)
        fd.close()

def do_mark_done(value, dimension, scout):
    fd = _lock()
    try:
        data = _read()
        seeds = data.setdefault("seeds", {})
        if value not in seeds:
            print("false")
            return 1
        seed = seeds[value]
        dims = seed.setdefault("dimensions", {})
        if dimension not in dims:
            # 维度不在列表: 追加并置 done（容忍 key 漂移）
            dims[dimension] = {"status": "done", "scout": scout}
        else:
            dims[dimension] = {"status": "done", "scout": scout}
        # 完成判定三态（与 coordinator.md all_done() 一致）：done / N/A / skipped 都算终结
        # 若只认 "done"，被标 N/A 的种子 recon_status 永不置 done → coordinator 空转不退出
        if all(isinstance(d, dict) and d.get("status") in ("done", "N/A", "skipped") for d in dims.values()):
            seed["recon_status"] = "done"
        _recalc(data)
        _write(data)
        print("true")
        return 0
    finally:
        fcntl.flock(fd, fcntl.LOCK_UN)
        fd.close()

def do_mark_skip(value, dimension, reason=""):
    """维度置 skipped（终结态，与 done/N/A 等价）。用于"该维度对本主机不适用"的收口，
    与 mark_done 区分：done=已侦察完成，skipped=判定无工作面/主机死。"""
    fd = _lock()
    try:
        data = _read()
        seeds = data.setdefault("seeds", {})
        if value not in seeds:
            print("false")
            return 1
        seed = seeds[value]
        dims = seed.setdefault("dimensions", {})
        dims[dimension] = {"status": "skipped", "scout": "dispatcher",
                           "reason": reason, "at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}
        if all(isinstance(d, dict) and d.get("status") in ("done", "N/A", "skipped") for d in dims.values()):
            seed["recon_status"] = "done"
        _recalc(data)
        _write(data)
        print("true")
        return 0
    finally:
        fcntl.flock(fd, fcntl.LOCK_UN)
        fd.close()


def do_close_seed(value, reason=""):
    """整颗种子收口：所有非终结维度 → skipped，recon_status=done。
    用于"死主机/无服务"（如 portal.vast.gov.vn：5 路独立验证无任何可达服务）。
    保留在资产清单里作为资产事实，但不再消耗任何 scout 槽位。"""
    fd = _lock()
    try:
        data = _read()
        seeds = data.setdefault("seeds", {})
        if value not in seeds:
            print("false")
            return 1
        seed = seeds[value]
        ts = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        n = 0
        for dim, ds in seed.setdefault("dimensions", {}).items():
            if not (isinstance(ds, dict) and ds.get("status") in ("done", "N/A", "skipped")):
                seed["dimensions"][dim] = {"status": "skipped", "scout": "dispatcher",
                                           "reason": reason, "at": ts}
                n += 1
        seed["recon_status"] = "done"
        seed["closed_at"] = ts
        seed["closed_reason"] = reason
        _recalc(data)
        _write(data)
        print(f"true {n}")
        return 0
    finally:
        fcntl.flock(fd, fcntl.LOCK_UN)
        fd.close()

def do_get(value):
    data = _read()
    s = data.get("seeds", {}).get(value)
    print(json.dumps(s, ensure_ascii=False) if s else "null")
    return 0 if s else 1

if __name__ == "__main__":
    cmd = sys.argv[1] if len(sys.argv) > 1 else ""
    try:
        if cmd == "register" and len(sys.argv) >= 6:
            _argv = [a for a in sys.argv[2:] if a != "--approved"]
            _approved = "--approved" in sys.argv[2:]
            sys.exit(do_register(_argv[0], _argv[1], _argv[2], _argv[3],
                                 _argv[4] if len(_argv) > 4 else "", approved=_approved))
        elif cmd == "mark_done" and len(sys.argv) == 5:
            sys.exit(do_mark_done(sys.argv[2], sys.argv[3], sys.argv[4]))
        elif cmd == "mark_skip" and len(sys.argv) >= 5:
            sys.exit(do_mark_skip(sys.argv[2], sys.argv[3], sys.argv[4] if len(sys.argv) > 4 else ""))
        elif cmd == "close_seed" and len(sys.argv) >= 4:
            sys.exit(do_close_seed(sys.argv[2], sys.argv[3] if len(sys.argv) > 3 else ""))
        elif cmd == "get" and len(sys.argv) == 3:
            sys.exit(do_get(sys.argv[2]))
        else:
            print(__doc__)
            sys.exit(2)
    except Exception as e:
        print("false")
        print(f"error: {e}", file=sys.stderr)
        sys.exit(1)
