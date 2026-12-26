#!/bin/bash
# role_gate.sh — 角色单实例闸门（2026-09-05 编号风暴根治）
# 用法: role_gate.sh <role> <sdir> <logfile> -- <cmd...>
#
# 机制: flock 机器级抢锁。抢不到 = 该角色已有存活实例持锁在岗 → 本实例直接退出。
#       抢到后 exec 启动角色进程（锁 fd 9 保持打开），进程退出内核自动释放锁，
#       无锁文件残留死锁。锁文件首行 "<pid> <时间>" 供 daemon 验活（kill -0）。
#
# 🔴 设计铁律：LLM 不参与抢锁决策 — 遵守率 = 脚本遵守率 = 100%。
#    事故史（yb6）：daemon 复活 / team-lead 补 spawn / 初始代三路人马各拉 dispatcher，
#    6 代同堂互相 dedup → fid 撞号重分配风暴 → 台账污染 → 被迫 FREEZE 全场停摆。
set -u
ROLE="${1:?role}"; SDIR="${2:?sdir}"; LOGFILE="${3:?log}"; shift 3
[ "${1:-}" = "--" ] && shift

LOCK_DIR="$SDIR/pipeline/.role_locks"
mkdir -p "$LOCK_DIR"
LOCK_FILE="$LOCK_DIR/$ROLE.lock"

exec 9>>"$LOCK_FILE"
if ! flock -n 9; then
    HOLDER=$(head -c 200 "$LOCK_FILE" 2>/dev/null | tr -d '\n')
    {
        echo "$(date '+%F %T') [role-gate:$ROLE] 已有实例持锁($HOLDER) — 单实例规则，本实例退出 pid=$$"
    } >> "$LOGFILE"
    exit 0
fi
printf '%s %s\n' "$$" "$(date '+%F %T')" > "$LOCK_FILE"
echo "$(date '+%F %T') [role-gate:$ROLE] pid=$$ 抢锁成功，启动: $*" >> "$LOGFILE"
exec "$@"
