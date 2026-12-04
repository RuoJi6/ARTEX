#!/bin/sh
# ARTEX 守护启动脚本（Linux / macOS / Docker ENTRYPOINT）
#
# 用法：
#   ./start.sh                       前台运行（Ctrl-C 停止）
#   nohup ./start.sh >artex.log 2>&1 &   后台常驻
#   ./start.sh -addr :9000           额外参数原样透传给 artex
#
# 它只做一件事：把 artex 跑起来，进程退出后按退出码决定要不要再拉起。
#
#   0      用户正常停止        → 退出循环
#   75     程序请求重启        → 立刻重跑（页面点了"一键更新"或"回滚"）
#   其他   崩溃                → 退避后重跑（1→2→4…最多 60 秒）
#
# 刻意不在这里做下载、SHA256 校验或换装：那些逻辑在 sh 和 bat 上要写两套，
# 而它们恰恰是最不能出错的一环——一旦换上跑不起来的二进制，本脚本会忠实地
# 反复拉起它，用户只能上机器手工救。所以校验/换装全部留在 Go 里（selfupdate 包），
# 由 artex 自己在启动时完成，脚本保持傻瓜化。
set -u

cd "$(dirname "$0")" || exit 1

detect_script_lang() {
	override=$(printf '%s' "${ARTEX_LANG:-}" | tr '[:upper:]' '[:lower:]')
	case "$override" in
		zh|zh_*|zh-*) printf 'zh\n'; return 0 ;;
		en|en_*|en-*) printf 'en\n'; return 0 ;;
	esac
	tz=""
	if [ -n "${TZ:-}" ]; then
		tz=${TZ#:}
	elif [ -r /etc/timezone ]; then
		tz=$(tr -d ' \t\r\n' < /etc/timezone 2>/dev/null || true)
	fi
	if [ -z "$tz" ] && [ -L /etc/localtime ]; then
		tz=$(readlink /etc/localtime 2>/dev/null || true)
	fi
	if [ -z "$tz" ] && command -v timedatectl >/dev/null 2>&1; then
		tz=$(timedatectl show -p Timezone --value 2>/dev/null || true)
	fi
	case "$tz" in
		*zoneinfo/*) tz=${tz#*zoneinfo/} ;;
	esac
	tz_lc=$(printf '%s' "$tz" | tr '[:upper:]' '[:lower:]')
	case "$tz_lc" in
		asia/shanghai|asia/chongqing|asia/chungking|asia/harbin|asia/kashgar|asia/urumqi|\
		asia/hong_kong|asia/macau|asia/macao|asia/taipei|\
		prc|roc|hongkong|etc/gmt-8|cst-8|cst-8:*|hkt|hkt-8*)
			printf 'zh\n'
			return 0
			;;
		"")
			abbr=$(date +%Z 2>/dev/null || true)
			offset=$(date +%z 2>/dev/null || true)
			if { [ "$abbr" = "CST" ] && [ "$offset" = "+0800" ]; } || [ "$abbr" = "HKT" ]; then
				printf 'zh\n'
				return 0
			fi
			;;
	esac
	printf 'en\n'
}

ARTEX_SCRIPT_LANG=$(detect_script_lang)
msg() {
	if [ "$ARTEX_SCRIPT_LANG" = "zh" ]; then
		printf '%s' "$1"
	else
		printf '%s' "$2"
	fi
}

BIN=./artex
[ -x "$BIN" ] || { printf '%s\n' "$(msg "[artex] 找不到可执行文件 $BIN" "[artex] Executable not found: $BIN")" >&2; exit 1; }
RESTART_CODE=75
MAX_DELAY=60

child=0
stopping=0

# 转发停止信号给 artex 本体。
#
# Docker 下这是必需的：docker stop 只把 SIGTERM 发给 PID 1（也就是本脚本），
# 不会发给子进程。不转发的话 artex 收不到信号、做不了优雅关闭，10 秒后被 SIGKILL
# 硬杀，正在跑的任务直接断在半路。
forward() {
	stopping=1
	if [ "$child" -ne 0 ]; then
		kill -TERM "$child" 2>/dev/null || true
	fi
}
trap forward INT TERM

delay=1
while :; do
	"$BIN" "$@" &
	child=$!

	# 信号会打断 wait 并让它返回 >128。此时子进程其实还在做优雅关闭，
	# 必须再 wait 一次才能拿到它真正的退出码。
	wait "$child"
	code=$?
	if [ "$code" -gt 128 ]; then
		wait "$child"
		code=$?
	fi
	child=0

	if [ "$stopping" -eq 1 ]; then
		printf '%s\n' "$(msg "[artex] 已停止" "[artex] Stopped")"
		exit 0
	fi

	case "$code" in
		0)
			printf '%s\n' "$(msg "[artex] 正常退出" "[artex] Exited cleanly")"
			exit 0
			;;
		"$RESTART_CODE")
			# 更新/回滚已就绪：重跑后 artex 会在启动时完成换装（见 selfupdate.Bootstrap）。
			printf '%s\n' "$(msg "[artex] 请求重启（应用新版本）…" "[artex] Restart requested (applying update)...")"
			delay=1
			;;
		*)
			printf '%s\n' "$(msg "[artex] 异常退出 (code=$code)，${delay}s 后重启" "[artex] Exited unexpectedly (code=$code), restarting in ${delay}s")" >&2
			sleep "$delay"
			delay=$((delay * 2))
			[ "$delay" -gt "$MAX_DELAY" ] && delay=$MAX_DELAY
			;;
	esac
done
