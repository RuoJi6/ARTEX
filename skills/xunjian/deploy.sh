#!/usr/bin/env bash
set -euo pipefail

# ═══════════════════════════════════════════════════════════════════════════════
# xunjian 一键部署脚本（2026-09-22 重写：符号链接部署，与本机拓扑一致）
#
# 用法:
#   bash deploy.sh                           # 自动检测：脚本所在目录即工程源目录
#   bash deploy.sh --source /path/to/xunjian-master-0811
#
# 职责（Claude Code 三层部署，缺一层都不生效）:
#   1. ~/.claude/skills/xunjian 建成指向工程目录的符号链接（skill 指令生效位置
#      —— 与工程是同一个目录，改源仓库即同步，新增/删除文件也自动同步）
#   2. agents/*.md 注册到 ~/.claude/agents/   （subagent 角色生效位置，独立副本，
#      改工程 agents/ 后需重跑本脚本）
#   3. hook_inject.py 路径改写 + 注册 ~/.claude/settings.json 的
#      UserPromptSubmit（hook_inject.py）与 SubagentStop（hook_dispatch_throttle.py）
#
# 幂等：重跑安全（符号链接用 ln -sfn 覆盖；已存在的实体目录会改名保留，不删除）。
# ═══════════════════════════════════════════════════════════════════════════════

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'
CYAN='\033[0;36m'; BOLD='\033[1m'; NC='\033[0m'
ok()   { echo -e "  ${GREEN}✓${NC} $1"; }
warn() { echo -e "  ${YELLOW}⚠${NC} $1"; }
err()  { echo -e "  ${RED}✗${NC} $1"; }
info() { echo -e "  ${CYAN}→${NC} $1"; }
step() { echo -e "\n${BOLD}[$1/8]${NC} $2"; }

# ── 定位源目录 ──────────────────────────────────────────────────────────────
SOURCE_DIR=""
if [[ "${1:-}" == "--source" && -n "${2:-}" ]]; then
    SOURCE_DIR="$(readlink -f "$2")"
elif [[ -f "$(dirname "$(readlink -f "$0")")/SKILL.md" ]]; then
    SOURCE_DIR="$(dirname "$(readlink -f "$0")")"
fi
if [[ -z "$SOURCE_DIR" ]]; then
    err "找不到工程源目录"
    echo "  用法: bash deploy.sh --source /path/to/xunjian-master-0811"
    exit 1
fi
if [[ ! -f "$SOURCE_DIR/SKILL.md" || ! -f "$SOURCE_DIR/hook_inject.py" ]]; then
    err "源目录不完整: $SOURCE_DIR"
    err "缺少 SKILL.md 或 hook_inject.py"
    exit 1
fi

CLAUDE_DIR="${HOME}/.claude"
SKILLS_DIR="${CLAUDE_DIR}/skills/xunjian"
AGENTS_DIR="${CLAUDE_DIR}/agents"
SETTINGS_FILE="${CLAUDE_DIR}/settings.json"
HOOK_FILE="$SOURCE_DIR/hook_inject.py"
THROTTLE_SRC="$SOURCE_DIR/deploy/hook_dispatch_throttle.py"
THROTTLE_DST="$(dirname "$SOURCE_DIR")/hook_dispatch_throttle.py"
THROTTLE_CMD="python3 ${THROTTLE_DST}"

echo -e "\n${BOLD}══════════════════════════════════════════════${NC}"
echo -e "${BOLD}  xunjian 一键部署（符号链接）${NC}"
echo -e "${BOLD}══════════════════════════════════════════════${NC}"
echo ""
echo -e "  工程源目录:  ${CYAN}${SOURCE_DIR}${NC}"
echo -e "  Skill 位置:  ${CYAN}${SKILLS_DIR}${NC}"
echo -e "  Agent 位置:  ${CYAN}${AGENTS_DIR}${NC}"
echo -e "  Hook 路径:   ${CYAN}${HOOK_FILE}${NC}"
echo -e "  Throttle:    ${CYAN}${THROTTLE_DST}${NC}"

# ── Step 1: 环境检查 ────────────────────────────────────────────────────────
step 1 "环境检查"
if command -v claude &>/dev/null; then
    ok "Claude Code CLI: $(claude --version 2>/dev/null || echo '已安装')"
else
    warn "claude 命令不在 PATH（skill 部署不受影响，只是本 shell 无法直接启动）"
fi
if command -v python3 &>/dev/null; then
    ok "Python: $(python3 --version 2>&1)"
else
    err "Python3 未安装，hook_inject.py 无法运行"
    exit 1
fi
if [[ "$(uname -s)" == "Linux" || "$(uname -s)" == "Darwin" ]]; then
    ok "系统: $(uname -s) $(uname -m)"
else
    err "不支持 Windows（hook 使用 fcntl 文件锁），请在 WSL2 中运行"
    exit 1
fi

# ── Step 2: 改写 hook_inject.py 路径（改源目录；skill 侧是符号链接，自动同步）──
step 2 "改写 hook_inject.py 路径候选"

[[ -f "${HOOK_FILE}.bak" ]] || cp "$HOOK_FILE" "${HOOK_FILE}.bak"

if grep -q '^_CANDIDATE_DIRS' "$HOOK_FILE"; then
    sed -i "s|^_CANDIDATE_DIRS = \[.*\]|_CANDIDATE_DIRS = [\"${SOURCE_DIR}\", \"${SKILLS_DIR}\"]|" "$HOOK_FILE"
    ok "_CANDIDATE_DIRS → [${SOURCE_DIR}, ${SKILLS_DIR}]"
else
    warn "未找到 _CANDIDATE_DIRS 行，跳过（请人工确认 $HOOK_FILE）"
fi

if grep -q '^[[:space:]]*ref_base = "/' "$HOOK_FILE"; then
    sed -i "s|^\([[:space:]]*\)ref_base = \"/.*\"|\1ref_base = \"${SKILLS_DIR}\"|" "$HOOK_FILE"
    ok "ref_base → ${SKILLS_DIR}"
else
    warn "未找到 ref_base 行，跳过"
fi

# ── Step 3: 创建目录 ────────────────────────────────────────────────────────
step 3 "创建目录结构"
mkdir -p "$AGENTS_DIR" "/tmp/xj_sessions" "$(dirname "$SKILLS_DIR")"
ok "Agent / Session 目录就绪（skill 目录由 Step 4 以符号链接建立）"

# ── Step 4: 建立 skill 目录符号链接 → 工程目录 ──────────────────────────────
step 4 "建立 skill 目录符号链接"
if [[ "$SKILLS_DIR" == "$SOURCE_DIR" ]]; then
    ok "skill 路径即工程目录，无需链接"
elif [[ -L "$SKILLS_DIR" ]]; then
    CUR_TARGET="$(readlink -f "$SKILLS_DIR" 2>/dev/null || true)"
    if [[ "$CUR_TARGET" == "$SOURCE_DIR" ]]; then
        ok "符号链接已存在且正确：$SKILLS_DIR → $SOURCE_DIR"
    else
        ln -sfn "$SOURCE_DIR" "$SKILLS_DIR"
        ok "符号链接已修正：$SKILLS_DIR → $SOURCE_DIR（原指向 ${CUR_TARGET:-未知}）"
    fi
else
    if [[ -e "$SKILLS_DIR" ]]; then
        REPLACED="${SKILLS_DIR}.replaced.$(date +%Y%m%d_%H%M%S)"
        mv "$SKILLS_DIR" "$REPLACED"
        warn "已存在的实体 skill 目录已改名保留：$REPLACED"
    fi
    ln -sfn "$SOURCE_DIR" "$SKILLS_DIR"
    ok "符号链接已建立：$SKILLS_DIR → $SOURCE_DIR"
fi

# ── Step 5: 注册 Agent 角色定义 ─────────────────────────────────────────────
step 5 "注册 Agent 角色定义到 $AGENTS_DIR"
AGENT_COUNT=0
for f in "$SOURCE_DIR"/agents/*.md; do
    [[ -f "$f" ]] || continue
    cp -f "$f" "$AGENTS_DIR/"
    ok "注册: $(basename "$f")"
    AGENT_COUNT=$((AGENT_COUNT + 1))
done
if [[ $AGENT_COUNT -eq 0 ]]; then
    err "未找到 Agent 定义文件（$SOURCE_DIR/agents/）"
    exit 1
fi
ok "共注册 ${AGENT_COUNT} 个 Agent 角色（独立副本：改工程 agents/ 后需重跑本脚本或手动 cp）"

# ── Step 6: 注册 Hook 到 settings.json ──────────────────────────────────────
step 6 "注册 Hooks（UserPromptSubmit + SubagentStop）"

HOOK_CMD="python3 ${HOOK_FILE}"

if [[ -f "$SETTINGS_FILE" ]]; then
    if grep -q "hook_inject.py" "$SETTINGS_FILE"; then
        python3 -c "
import json
with open('$SETTINGS_FILE') as f:
    s = json.load(f)
for group in s.get('hooks', {}).get('UserPromptSubmit', []):
    for h in group.get('hooks', []):
        if 'hook_inject.py' in h.get('command', ''):
            h['command'] = '$HOOK_CMD'
with open('$SETTINGS_FILE', 'w') as f:
    json.dump(s, f, indent=2, ensure_ascii=False)
"
        ok "Hook 已存在，路径已更新: $HOOK_CMD"
    else
        python3 -c "
import json
with open('$SETTINGS_FILE') as f:
    s = json.load(f)
s.setdefault('hooks', {}).setdefault('UserPromptSubmit', []).append({
    'matcher': '',
    'hooks': [{'type': 'command', 'command': '$HOOK_CMD'}]
})
with open('$SETTINGS_FILE', 'w') as f:
    json.dump(s, f, indent=2, ensure_ascii=False)
"
        ok "Hook 已追加到现有 settings.json"
    fi
else
    python3 -c "
import json
s = {'hooks': {'UserPromptSubmit': [{
    'matcher': '',
    'hooks': [{'type': 'command', 'command': '$HOOK_CMD'}]
}]}}
with open('$SETTINGS_FILE', 'w') as f:
    json.dump(s, f, indent=2, ensure_ascii=False)
"
    ok "已创建 settings.json 并注册 Hook"
fi

# ── SubagentStop 节流 Hook（与开发机拓扑一致：脚本放工程父目录）──────────────
if [[ -f "$THROTTLE_SRC" ]]; then
    if [[ "$THROTTLE_SRC" == "$THROTTLE_DST" ]]; then
        ok "SubagentStop 节流脚本即源文件：$THROTTLE_DST"
    elif [[ -f "$THROTTLE_DST" ]] && cmp -s "$THROTTLE_SRC" "$THROTTLE_DST"; then
        ok "SubagentStop 节流脚本已存在且一致：$THROTTLE_DST"
    else
        cp -f "$THROTTLE_SRC" "$THROTTLE_DST"
        ok "已安装 SubagentStop 节流脚本：$THROTTLE_DST"
    fi

    python3 - "$SETTINGS_FILE" "$THROTTLE_CMD" <<'PY'
import json, sys
path, cmd = sys.argv[1], sys.argv[2]
with open(path) as f:
    s = json.load(f)
groups = s.setdefault('hooks', {}).setdefault('SubagentStop', [])
updated = False
for group in groups:
    for h in group.get('hooks', []):
        if 'hook_dispatch_throttle.py' in h.get('command', ''):
            h['command'] = cmd
            updated = True
if not updated:
    groups.append({'matcher': '', 'hooks': [{'type': 'command', 'command': cmd}]})
with open(path, 'w') as f:
    json.dump(s, f, indent=2, ensure_ascii=False)
PY
    ok "SubagentStop Hook 已注册: $THROTTLE_CMD"
else
    warn "未找到 $THROTTLE_SRC，跳过 SubagentStop 注册"
fi

# ── Step 7: 验证 Hook ───────────────────────────────────────────────────────
step 7 "验证 Hook"

LATEST_BACKUP=""
if [[ -f /tmp/xj_latest_session ]]; then
    LATEST_BACKUP="$(cat /tmp/xj_latest_session)"
fi

TEST_OUTPUT=$(echo '{"prompt":"/xunjian full deploy-test-target.invalid","sessionId":"deploy-test-000"}' \
    | python3 "$HOOK_FILE" 2>/dev/null || true)

if echo "$TEST_OUTPUT" | python3 -c "import sys,json; json.load(sys.stdin)" 2>/dev/null; then
    ok "Hook 返回有效 JSON"
else
    err "Hook 测试失败，输出:"
    echo "$TEST_OUTPUT" | head -5
fi

if [[ -n "$LATEST_BACKUP" ]]; then
    printf '%s' "$LATEST_BACKUP" > /tmp/xj_latest_session
    ok "已恢复 /tmp/xj_latest_session → $LATEST_BACKUP"
else
    rm -f /tmp/xj_latest_session
fi
rm -rf /tmp/xj_sessions/deploy-test-000 2>/dev/null || true

# ── Step 8: 最终验证 ────────────────────────────────────────────────────────
step 8 "最终验证"
PASS=true

[[ -f "$SKILLS_DIR/SKILL.md" ]] && ok "SKILL.md ✓" || { err "SKILL.md 缺失"; PASS=false; }
[[ -f "$SKILLS_DIR/hook_inject.py" ]] && ok "hook_inject.py ✓" || { err "hook_inject.py 缺失"; PASS=false; }

SRC_INO="$(ls -i "$SOURCE_DIR/SKILL.md" 2>/dev/null | awk '{print $1}')"
DST_INO="$(ls -i "$SKILLS_DIR/SKILL.md" 2>/dev/null | awk '{print $1}')"
if [[ "$SKILLS_DIR" == "$SOURCE_DIR" ]]; then
    ok "skill 路径即工程目录 ✓"
elif [[ -L "$SKILLS_DIR" && "$(readlink -f "$SKILLS_DIR" 2>/dev/null)" == "$SOURCE_DIR" ]]; then
    ok "skill 目录为符号链接 → 工程 ✓（改源仓库即同步，无需重跑）"
elif [[ -n "$SRC_INO" && "$SRC_INO" == "$DST_INO" ]]; then
    ok "skill 目录与工程同 inode ✓"
else
    err "skill 目录未正确指向工程（既非符号链接也非同 inode）"
    PASS=false
fi

for f in "$SOURCE_DIR"/agents/*.md; do
    [[ -f "$f" ]] || continue
    base=$(basename "$f")
    if [[ -f "$AGENTS_DIR/$base" ]] && cmp -s "$f" "$AGENTS_DIR/$base"; then
        ok "Agent: $base ✓（生效副本与源一致）"
    else
        err "Agent: $base 生效副本缺失或不一致"
        PASS=false
    fi
done

if [[ -f "$THROTTLE_DST" ]]; then
    ok "hook_dispatch_throttle.py ✓ ($THROTTLE_DST)"
else
    err "hook_dispatch_throttle.py 缺失"
    PASS=false
fi

if grep -q "hook_inject.py" "$SETTINGS_FILE" 2>/dev/null && grep -q "hook_dispatch_throttle.py" "$SETTINGS_FILE" 2>/dev/null; then
    ok "settings.json 两个 Hook ✓（UserPromptSubmit + SubagentStop）"
else
    err "settings.json Hook 不完整（需要 UserPromptSubmit + SubagentStop）"
    PASS=false
fi

echo ""
if $PASS; then
    echo -e "${GREEN}${BOLD}══════════════════════════════════════════════${NC}"
    echo -e "${GREEN}${BOLD}  部署完成！${NC}"
    echo -e "${GREEN}${BOLD}══════════════════════════════════════════════${NC}"
    echo ""
    echo -e "  启动 Claude Code，输入:"
    echo -e "  ${CYAN}/xunjian full 目标域名${NC}"
    echo ""
    echo -e "  可用模式: full | apk | web | recon | rce | attack | audit | cloud"
    echo ""
    echo -e "  部署说明见: ${SOURCE_DIR}/DEPLOY.md"
else
    echo -e "${RED}${BOLD}══════════════════════════════════════════════${NC}"
    echo -e "${RED}${BOLD}  部署未完成，请检查上方错误${NC}"
    echo -e "${RED}${BOLD}══════════════════════════════════════════════${NC}"
    exit 1
fi
