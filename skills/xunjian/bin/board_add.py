#!/usr/bin/env python3
"""board_add.py — findings 唯一写入口（事件溯源版, 2026-09-04 根治改造）

接口与旧版完全一致（add/update/rename/delete/ids），内部全部改为：
  append 事件到 {SDIR}/board_events/pending/ → 立即 fold 物化 findings_board.json

为什么：board.json 从"真相"降级为"物化快照"。真相 = board_events/ 事件流。
任何进程直写 board.json（LLM 绕过 CLI 的 json.dump 野写）都会在下一次 fold
时被全量重建冲掉——丢更新在架构上不可能再发生。

保留 flock 的唯一用途：串行化 next 号计算段（防两个 board_add 并发算同号）。
写入本身无需锁：一事件一文件（文件名 ts+random 全局唯一）+ rename 原子。

用法:
  python3 bin/board_add.py add --payload '<json>'          # 追加(自动分配或指定 id)
  python3 bin/board_add.py add --payload-file <path.json>
  python3 bin/board_add.py update --id F123 --payload '<json>'   # 合并字段(null 值=删字段)
  python3 bin/board_add.py rename --id F111 --new-id F115 [--by X]
  python3 bin/board_add.py delete --id F123 [--by X]
  python3 bin/board_add.py ids

payload 里带毒 id（非 F\\d{1,3} 短号，如 F1788546964/F-CGIS-001）会被拒绝，
分配规范短号并记入 alias 表（后续旧 fid 引用自动路由）。
退出码 0=成功, 1=失败(输出 JSON error)。
"""
import argparse
import fcntl
import json
import os
import re
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import board_events as be

# 【fix 2026-09-21】SDIR 优先取 XJ_SDIR 环境变量（与 seed_register_cli.py 对齐）。
# 旧实现写死脚本父目录：在 /tmp/test 会话里调用会静默把事件写进技能目录的 board，
# 造成跨项目 board 污染 + 本会话 update 全部返回 ok 却对 /tmp/test 不生效。
SDIR = os.environ.get("XJ_SDIR") or os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
BOARD = be.board_path(SDIR)
LOCK = BOARD + ".lock"
NORM_FID = re.compile(r"^F\d{1,3}$")


def lock_acquire():
    lf = open(LOCK, "a+")
    fcntl.flock(lf, fcntl.LOCK_EX)
    return lf


def lock_release(lf):
    fcntl.flock(lf, fcntl.LOCK_UN)
    lf.close()


def load_board():
    with open(BOARD) as f:
        return json.load(f)


def alloc_id(b, preferred=None):
    """计算下一个规范短号（毒 preferred 一律忽略并返回要记 alias 的原值信息）。"""
    used = {str(f.get("id")) for f in be._findings_list(b)}
    if preferred:
        if not NORM_FID.match(preferred):
            return None, preferred  # 毒 id → 折叠时由 alias 机制接管
        if preferred in used:
            raise ValueError(f"id {preferred} 已占用")
        n = int(preferred[1:])
        b["next_finding_id"] = max(b.get("next_finding_id", 1), n + 1)
        return preferred, None
    n = b.get("next_finding_id", 1)
    while f"F{n:03d}" in used or f"F{n}" in used:
        n += 1
    b["next_finding_id"] = n + 1
    return f"F{n:03d}", None


def main():
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(dest="cmd", required=True)

    p_add = sub.add_parser("add")
    p_add.add_argument("--payload")
    p_add.add_argument("--payload-file")
    p_add.add_argument("--actor", default=os.environ.get("XJ_ACTOR", "cli"))

    p_up = sub.add_parser("update")
    p_up.add_argument("--id", required=True)
    p_up.add_argument("--payload", required=True)
    p_up.add_argument("--actor", default=os.environ.get("XJ_ACTOR", "cli"))

    p_ren = sub.add_parser("rename")
    p_ren.add_argument("--id", required=True)
    p_ren.add_argument("--new-id", required=True)
    p_ren.add_argument("--by", help="discovered_by 限定")
    p_ren.add_argument("--actor", default=os.environ.get("XJ_ACTOR", "cli"))

    p_del = sub.add_parser("delete")
    p_del.add_argument("--id", required=True)
    p_del.add_argument("--by", required=True, help="discovered_by 限定（必填，wd_r50）")
    p_del.add_argument("--actor", default=os.environ.get("XJ_ACTOR", "cli"))

    p_link = sub.add_parser("link")
    p_link.add_argument("--id", required=True, help="finding id（F169）")
    p_link.add_argument("--ref", required=True, help="r0XX_ref（r204）；变引用唯一入口")
    p_link.add_argument("--actor", default=os.environ.get("XJ_ACTOR", "cli"))

    p_seed = sub.add_parser("seed")
    p_seed.add_argument("--payload", required=True)
    p_seed.add_argument("--actor", default=os.environ.get("XJ_ACTOR", "cli"))

    p_asset = sub.add_parser("asset")
    p_asset.add_argument("--payload", required=True)
    p_asset.add_argument("--actor", default=os.environ.get("XJ_ACTOR", "cli"))

    sub.add_parser("ids")

    args = ap.parse_args()
    ts = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())

    # ids 是只读：物化后直接读快照，无需锁
    if args.cmd == "ids":
        be.fold(SDIR)
        b = load_board()
        print(json.dumps(sorted(str(f.get("id")) for f in be._findings_list(b)), ensure_ascii=False))
        return 0

    lf = lock_acquire()
    try:
        # 先物化：把 pending 事件折叠进快照，读到的一定是全量已提交状态
        be.fold(SDIR)
        b = load_board()

        if args.cmd == "add":
            payload = json.loads(args.payload if args.payload else open(args.payload_file).read())
            raw_id = str(payload.get("id", "")).strip()
            fid, poison = alloc_id(b, raw_id or None)
            entry = dict(payload)
            entry.pop("id", None)
            # 查重: 同 discovered_by+endpoint+type 已存在则拒绝（沿用旧语义）
            for f in be._findings_list(b):
                if (f.get("discovery_by") == entry.get("discovered_by") or f.get("discovered_by") == entry.get("discovered_by")) \
                        and f.get("endpoint") == entry.get("endpoint") \
                        and f.get("type") == entry.get("type") \
                        and entry.get("endpoint") and entry.get("type"):
                    print(json.dumps({"status": "dup", "existing_id": f.get("id"), "id": f.get("id")}))
                    return 0
            if poison:
                # 毒 fid：事件带原毒值 → fold 时 norm_fid 分配规范号并记 alias
                be.append_event(SDIR, "finding_upsert", {**entry, "fid": poison, "timestamp": ts}, args.actor)
                be.fold(SDIR)
                canonical = load_board().get("_fid_alias", {}).get(poison)
                if not canonical:
                    print(json.dumps({"status": "error", "error": "poison id fold 失败"}))
                    return 1
                print(json.dumps({"status": "ok", "id": canonical, "alias_from": poison}))
                return 0
            entry["timestamp"] = ts
            be.append_event(SDIR, "finding_upsert", {**entry, "fid": fid}, args.actor)
            be.fold(SDIR)
            print(json.dumps({"status": "ok", "id": fid}))
            return 0

        if args.cmd == "update":
            payload = json.loads(args.payload)
            if payload.get("r0XX_ref") and not re.fullmatch(r"r\d{3}", str(payload["r0XX_ref"])):
                print(json.dumps({"status": "error", "error": "bad r0XX_ref format"}))
                return 1
            null_fields = [k for k, v in payload.items() if v is None]
            set_fields = {k: v for k, v in payload.items() if v is not None}
            fl = be._findings_list(b)
            hit = resolve_entry(b, args.id)
            if hit is None:
                print(json.dumps({"status": "error", "error": f"id {args.id} 不存在"}))
                return 1
            if set_fields:
                be.append_event(SDIR, "finding_upsert", {**set_fields, "fid": hit.get("id")}, args.actor)
            if null_fields:
                be.append_event(SDIR, "field_delete", {"fid": hit.get("id"), "fields": null_fields}, args.actor)
            if set_fields or null_fields:
                be.fold(SDIR)
            print(json.dumps({"status": "ok", "id": hit.get("id")}))
            return 0

        if args.cmd == "link":
            if not re.fullmatch(r"r\d{3}", args.ref):
                print(json.dumps({"status": "error", "error": "bad r0XX_ref format"}))
                return 1
            hit = resolve_entry(b, args.id)
            if hit is None:
                print(json.dumps({"status": "error", "error": f"id {args.id} 不存在"}))
                return 1
            be.append_event(SDIR, "r0xx_link", {"fid": hit.get("id"), "r0XX_ref": args.ref}, args.actor)
            be.fold(SDIR)
            print(json.dumps({"status": "ok", "id": hit.get("id"), "r0XX_ref": args.ref}))
            return 0

        if args.cmd == "seed":
            be.append_event(SDIR, "seed_upsert", json.loads(args.payload), args.actor)
            be.fold(SDIR)
            print(json.dumps({"status": "ok", "seed": json.loads(args.payload).get("value")}))
            return 0

        if args.cmd == "asset":
            be.append_event(SDIR, "asset_upsert", json.loads(args.payload), args.actor)
            be.fold(SDIR)
            print(json.dumps({"status": "ok"}))
            return 0

        if args.cmd == "rename":
            new_id = args.new_id.upper()
            used = {str(f.get("id")) for f in be._findings_list(b) if str(f.get("id")) != args.id}
            if new_id in used:
                print(json.dumps({"status": "error", "error": f"{new_id} 已占用"}))
                return 1
            hit = resolve_entry(b, args.id, by=args.by)
            if hit is None:
                print(json.dumps({"status": "error", "error": f"id {args.id} 未找到(by={args.by})"}))
                return 1
            note = f"原{args.id}重编号(watchdog D级 ID 冲突修复, {ts})"
            if args.by:
                note += f"; 发现者 {args.by}"
            be.append_event(SDIR, "fid_rename", {"old_id": args.id, "new_id": new_id, "by": args.by, "note": note}, args.actor)
            be.fold(SDIR)
            print(json.dumps({"status": "ok", "old_id": args.id, "new_id": new_id}))
            return 0

        if args.cmd == "delete":
            if args.by == "unknown":
                print(json.dumps({"status": "error", "error": "by=unknown 拒绝：先补 discovered_by 归因"}))
                return 1
            hit = resolve_entry(b, args.id, by=args.by)
            if hit is None:
                print(json.dumps({"status": "error", "error": f"id {args.id} 未找到(by={args.by})"}))
                return 1
            be.append_event(SDIR, "delete", {"fid": hit.get("id"), "by": args.by}, args.actor)
            be.fold(SDIR)
            print(json.dumps({"status": "ok", "deleted_id": hit.get("id")}))
            return 0
    finally:
        lock_release(lf)


def resolve_entry(b, key, by=None):
    fid, entry = be.resolve_fid(b, key)
    if entry is None:
        return None
    if by and entry.get("discovered_by") != by:
        return None
    return entry


if __name__ == "__main__":
    sys.exit(main())
