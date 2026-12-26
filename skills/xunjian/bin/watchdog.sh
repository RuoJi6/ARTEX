#!/usr/bin/env bash
# watchdog.sh — xunjian per-project daemon watchdog
# 由 cron 每2分钟调用（xj_init 注册 */2）: bash watchdog.sh /path/to/sdir
# 检查 queue_daemon.py 存活，若死了自动重启

set -euo pipefail

SDIR="${1:-}"
[[ -z "$SDIR" ]] && echo "[watchdog] ERROR: SDIR 未指定" && exit 1
[[ ! -d "$SDIR" ]] && echo "[watchdog] ERROR: SDIR 不存在: $SDIR" && exit 1

BIN_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SKILL_DIR="$(dirname "$BIN_DIR")"
PID_FILE="$SDIR/daemon.pid"
DAEMON_LOG="$SDIR/daemon.log"
HB_FILE="$SDIR/daemon_heartbeat"
TS="$(date '+%Y-%m-%d %H:%M:%S')"

restart_daemon() {
    # 项目级 env 注入（【P0-1 接线】daemon.env 由 xj_init.sh 生成，含 XJ_SESSION_DISPATCH=1；
    # 存在才加载，显式 0 的存量项目不受影响。缺 env 时 queue_daemon 自身默认也是 1，双保险。）
    if [[ -f "$SDIR/daemon.env" ]]; then
        set -a; source "$SDIR/daemon.env"; set +a
    fi
    if [[ ! -f "$BIN_DIR/queue_daemon.py" ]]; then
        echo "[$TS][watchdog] CRITICAL: queue_daemon.py 不存在！机器兜底失效！路径: $BIN_DIR/queue_daemon.py" >&2
        exit 1
    fi
    nohup python3 "$BIN_DIR/queue_daemon.py" \
        --sdir "$SDIR" \
        --skill-dir "$SKILL_DIR" \
        >> "$DAEMON_LOG" 2>&1 &
    # 不覆盖 pid 文件：daemon 仅在 flock 成功后自写 pid。
    # $! 可能是 wrapper/瞬时进程；失败实例(flock 拒)写入的 pid 会误导后续健康检查。
    sleep 1
    if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
        echo "[$TS][watchdog] daemon 重启成功 (PID=$(cat "$PID_FILE"))"
    else
        echo "[$TS][watchdog] daemon 重启失败（flock 拒或启动异常），见 $DAEMON_LOG" >&2
    fi
}

# ── 检查 PID 文件 ─────────────────────────────────────────────────────────────
if [[ ! -f "$PID_FILE" ]]; then
    echo "[$TS][watchdog] PID 文件不存在，重启 daemon"
    restart_daemon
    exit 0
fi

PID=$(cat "$PID_FILE" 2>/dev/null || true)

# ── 检查进程是否存活 ──────────────────────────────────────────────────────────
if [[ -z "$PID" ]] || ! kill -0 "$PID" 2>/dev/null; then
    echo "[$TS][watchdog] daemon 已死（PID=$PID），重启中..."
    rm -f "$PID_FILE"
    restart_daemon
    exit 0
fi

# ── 检查心跳时间（超过 5 分钟无心跳也重启）────────────────────────────────────
if [[ -f "$HB_FILE" ]]; then
    HB_AGE=$(( $(date +%s) - $(stat -c %Y "$HB_FILE" 2>/dev/null || echo 0) ))
    if (( HB_AGE > 300 )); then
        echo "[$TS][watchdog] 心跳超时 ${HB_AGE}s，kill + 重启 daemon (PID=$PID)"
        kill "$PID" 2>/dev/null || true
        sleep 2
        kill -9 "$PID" 2>/dev/null || true
        rm -f "$PID_FILE"
        restart_daemon
        exit 0
    fi
fi

echo "[$TS][watchdog] daemon 正常 (PID=$PID)"
exit 0
