#!/usr/bin/env bash
# xj_stop.sh — 停止指定 xunjian 项目的 daemon 并注销 cron
# 用法: bash xj_stop.sh /path/to/sdir
set -euo pipefail

SDIR="${1:-}"
[[ -z "$SDIR" ]] && echo "用法: bash xj_stop.sh /path/to/sdir" && exit 1

PID_FILE="$SDIR/daemon.pid"
TS=$(date '+%Y-%m-%d %H:%M:%S')

# ── 停止 daemon ───────────────────────────────────────────────────────────────
if [[ -f "$PID_FILE" ]]; then
    PID=$(cat "$PID_FILE")
    if kill -0 "$PID" 2>/dev/null; then
        kill "$PID"
        echo "[$TS] daemon stopped (PID=$PID)"
    else
        echo "[$TS] daemon already stopped (PID=$PID)"
    fi
    rm -f "$PID_FILE"
else
    echo "[$TS] PID 文件不存在，daemon 可能未运行"
fi

# ── 注销 cron ─────────────────────────────────────────────────────────────────
SLUG=$(basename "$SDIR" | sed 's/_[0-9]\{8\}_[0-9]\{6\}$//' | sed 's/_[0-9]*$//')
CRON_MARKER="xunjian-watchdog-"

# 移除所有包含该 sdir 的 cron 条目
if crontab -l 2>/dev/null | grep -q "$SDIR"; then
    crontab -l 2>/dev/null | grep -v "$SDIR" | crontab -
    echo "[$TS] watchdog cron 已移除（sdir: $SDIR）"
else
    echo "[$TS] 未找到对应 cron 条目"
fi

echo "[$TS] 项目 $SDIR 已停止"
