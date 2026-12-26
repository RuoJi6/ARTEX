#!/usr/bin/env bash
# ceiling_check.sh <report_file>
# Exit 0 = 可以宣告天花板；非零 = 硬阻塞，必须继续攻击
# 这是机器检查，不是建议。非零退出 = 禁止写 ceiling_report。

set -euo pipefail
REPORT="${1:-}"
if [[ -z "$REPORT" || ! -f "$REPORT" ]]; then
  echo "用法: ceiling_check.sh <report_file>" >&2
  exit 2
fi

ERRORS=0

# ── 1. "待" 字检测（未执行假设）────────────────────────────────────────────
PENDING=$(grep -nP '待深挖|待测试|待验证|待受控|待条件' "$REPORT" || true)
if [[ -n "$PENDING" ]]; then
  echo "[BLOCK-1] 头脑风暴中存在未执行假设（含待字）:"
  echo "$PENDING"
  echo "-> 必须先执行这些方向，才允许退出。"
  ERRORS=$((ERRORS+1))
fi

# ── 2. 省略检测（禁止任何形式的省略）──────────────────────────────────────
ELLIPSIS=$(grep -nP '\.\.\.|truncated|omitted' "$REPORT" || true)
ELLIPSIS2=$(grep -n '省略\|部分输出\|部分内容' "$REPORT" || true)
if [[ -n "$ELLIPSIS" || -n "$ELLIPSIS2" ]]; then
  echo "[BLOCK-2] 报告中存在省略标记（违反省略红线）:"
  [[ -n "$ELLIPSIS" ]]  && echo "$ELLIPSIS"
  [[ -n "$ELLIPSIS2" ]] && echo "$ELLIPSIS2"
  echo "-> 所有 request/response/命令输出必须完整落盘，禁止任何形式省略。"
  ERRORS=$((ERRORS+1))
fi

# ── 3. 头脑风暴轮数（≥2轮）────────────────────────────────────────────────
ROUNDS=$(grep -cP '^###\s+第[1-9一二三四五六七八九十]+轮' "$REPORT" || true)
if [[ "$ROUNDS" -lt 2 ]]; then
  echo "[BLOCK-3] 头脑风暴轮数不足：发现 ${ROUNDS} 轮，要求 >=2 轮"
  ERRORS=$((ERRORS+1))
fi

# ── 4a. §13 头脑风暴代码块数量 ──────────────────────────────────────────────
SEC13_START=$(grep -n '## .13' "$REPORT" | head -1 | cut -d: -f1 || true)
# 🔴 用"自我说服记录"章节头作为边界，避免误命中 §13 正文里出现的"Q1"字样
SELFQ_START=$(grep -n '### 自我说服记录' "$REPORT" | head -1 | cut -d: -f1 || true)
# 兜底：如无"自我说服记录"标题，退回找 Q1 行（兼容自审Q1/Q1 + 全半角冒号）
[[ -z "$SELFQ_START" ]] && SELFQ_START=$(grep -nE '(自审)?Q1([^0-9]|$)' "$REPORT" | head -1 | cut -d: -f1 || true)
if [[ -n "$SEC13_START" && -n "$SELFQ_START" && "$SELFQ_START" -gt "$SEC13_START" ]]; then
  BT_BLOCKS=$(sed -n "${SEC13_START},${SELFQ_START}p" "$REPORT" | grep -cP '^\s*```' || true)
  if [[ "$BT_BLOCKS" -lt 12 ]]; then
    echo "[BLOCK-4a] §13 头脑风暴代码块不足：发现 ${BT_BLOCKS} 个，要求 >=12（6假设x开闭）"
    echo "-> 每个假设必须有完整执行记录（完整 request/response 或命令+输出）"
    ERRORS=$((ERRORS+1))
  fi
fi

# ── 4b. §13 空代码块检测 ─────────────────────────────────────────────────────
if [[ -n "$SEC13_START" && -n "$SELFQ_START" && "$SELFQ_START" -gt "$SEC13_START" ]]; then
  # 提取 §13 到"自我说服记录"章节之间的内容，检测连续两行都是 ``` 的空块
  EMPTY_BLOCKS=$(sed -n "${SEC13_START},${SELFQ_START}p" "$REPORT" | \
    python3 -c "
import sys
lines = sys.stdin.readlines()
empty = 0
i = 0
while i < len(lines)-1:
    a = lines[i].strip()
    b = lines[i+1].strip()
    if a == '\`\`\`' and b == '\`\`\`':
        empty += 1
        i += 2
    else:
        i += 1
print(empty)
" || true)
  if [[ "${EMPTY_BLOCKS:-0}" -gt 0 ]]; then
    echo "[BLOCK-4b] §13 发现 ${EMPTY_BLOCKS} 个空代码块（反引号内无内容）"
    echo "-> 空代码块 = 未执行 = 不构成证据，必须填入实际命令和响应"
    ERRORS=$((ERRORS+1))
  fi
fi

# ── 5. §13 自审 Q1-Q11 是否全部出现 ────────────────────────────────────────
# 匹配兼容 "自审Q1："（模板全角冒号）与 "Q1:"（半角）两种写法；数字后边界避免 Q1 误命中 Q10/Q11
for Q in Q1 Q2 Q3 Q4 Q5 Q6 Q7 Q8 Q9 Q10 Q11; do
  QNUM="${Q##Q}"
  if ! grep -qE "(自审)?Q${QNUM}([^0-9]|$)" "$REPORT"; then
    echo "[BLOCK-5] §13 缺少 自审${Q}"
    ERRORS=$((ERRORS+1))
  fi
done

# ── 5b. 自审 Q 答案最低行数（≥2行非空内容）──────────────────────────────────
# Q2 也要检查（代码块数量由 BLOCK-6 单独验证，行数这里一起查）
for Q in Q1 Q2 Q3 Q4 Q5 Q6 Q7 Q8 Q9 Q10 Q11; do
  QNUM="${Q##Q}"
  QNUMPLUS=$((QNUM+1))
  QLINE=$(grep -nE "(自审)?Q${QNUM}([^0-9]|$)" "$REPORT" | head -1 | cut -d: -f1 || true)
  QNEXT=$(grep -nE "(自审)?Q${QNUMPLUS}([^0-9]|$)" "$REPORT" | head -1 | cut -d: -f1 || true)
  if [[ -n "$QLINE" ]]; then
    END_LINE="${QNEXT:-$((QLINE+50))}"
    if [[ "$END_LINE" -le "$QLINE" ]]; then
      END_LINE=$((QLINE+50))
    fi
    Q_LINES=$(sed -n "$((QLINE+1)),${END_LINE}p" "$REPORT" | grep -cP '\S' || true)
    if [[ "$Q_LINES" -lt 2 ]]; then
      echo "[BLOCK-5b] 自审${Q} 内容不足（${Q_LINES} 行，要求 >=2 行实质内容）"
      echo "-> 一行回答不是答案，必须有具体列举或执行证据"
      ERRORS=$((ERRORS+1))
    fi
  fi
done

# ── 6. 自审Q2 必须含代码块（客观阻塞必须有执行命令+输出）──────────────────────
Q2_START=$(grep -nE '(自审)?Q2([^0-9]|$)' "$REPORT" | head -1 | cut -d: -f1 || true)
Q3_START=$(grep -nE '(自审)?Q3([^0-9]|$)' "$REPORT" | head -1 | cut -d: -f1 || true)
if [[ -n "$Q2_START" && -n "$Q3_START" && "$Q3_START" -gt "$Q2_START" ]]; then
  Q2_BLOCKS=$(sed -n "${Q2_START},${Q3_START}p" "$REPORT" | grep -cP '^\s*```' || true)
  if [[ "$Q2_BLOCKS" -lt 2 ]]; then
    echo "[BLOCK-6] Q2 缺少执行证据代码块（要求 >=1 个完整代码块含命令+输出）"
    echo "-> 每条客观阻塞必须有对应命令+完整输出，找不到 = 未测试 = 必须去试"
    ERRORS=$((ERRORS+1))
  fi
  # Q2 空块检测
  Q2_EMPTY=$(sed -n "${Q2_START},${Q3_START}p" "$REPORT" | \
    python3 -c "
import sys
lines = sys.stdin.readlines()
empty = 0
i = 0
while i < len(lines)-1:
    a = lines[i].strip()
    b = lines[i+1].strip()
    if a == '\`\`\`' and b == '\`\`\`':
        empty += 1
        i += 2
    else:
        i += 1
print(empty)
" || true)
  if [[ "${Q2_EMPTY:-0}" -gt 0 ]]; then
    echo "[BLOCK-6b] Q2 发现 ${Q2_EMPTY} 个空代码块"
    echo "-> 客观阻塞的执行记录不能为空"
    ERRORS=$((ERRORS+1))
  fi
fi

# ── 7. §12 利用最大化 6 条必须各有非空代码块 ────────────────────────────────
SEC12_START=$(grep -n '## .12' "$REPORT" | head -1 | cut -d: -f1 || true)
SEC13_START2=$(grep -n '## .13' "$REPORT" | head -1 | cut -d: -f1 || true)
if [[ -n "$SEC12_START" && -n "$SEC13_START2" && "$SEC13_START2" -gt "$SEC12_START" ]]; then
  S12_BLOCKS=$(sed -n "${SEC12_START},${SEC13_START2}p" "$REPORT" | grep -cP '^\s*```' || true)
  if [[ "$S12_BLOCKS" -lt 12 ]]; then
    echo "[BLOCK-7a] §12 代码块不足：发现 ${S12_BLOCKS} 个，要求 >=12（6条各一完整代码块）"
    echo "-> §12 每一条必须有实际执行命令+完整响应，不是推测"
    ERRORS=$((ERRORS+1))
  fi
  S12_EMPTY=$(sed -n "${SEC12_START},${SEC13_START2}p" "$REPORT" | \
    python3 -c "
import sys
lines = sys.stdin.readlines()
empty = 0
i = 0
while i < len(lines)-1:
    a = lines[i].strip()
    b = lines[i+1].strip()
    if a == '\`\`\`' and b == '\`\`\`':
        empty += 1
        i += 2
    else:
        i += 1
print(empty)
" || true)
  if [[ "${S12_EMPTY:-0}" -gt 0 ]]; then
    echo "[BLOCK-7b] §12 发现 ${S12_EMPTY} 个空代码块 = 未执行"
    echo "-> §12 每条执行/响应代码块必须有实际内容"
    ERRORS=$((ERRORS+1))
  fi
fi

# ── 8. 跨轮综合是否出现 ────────────────────────────────────────────────────
if ! grep -q '跨轮综合' "$REPORT"; then
  echo "[BLOCK-8] 缺少跨轮综合记录"
  ERRORS=$((ERRORS+1))
fi

# ── 9. 自我说服结论是否出现且有实质内容 ────────────────────────────────────
if ! grep -q '自我说服结论' "$REPORT"; then
  echo "[BLOCK-9] 缺少自我说服结论"
  ERRORS=$((ERRORS+1))
else
  CONC_LINE=$(grep -n '自我说服结论' "$REPORT" | head -1 | cut -d: -f1 || true)
  CONC_CONTENT=$(tail -n "+$((CONC_LINE+1))" "$REPORT" | head -5 | grep -cP '\S' || true)
  if [[ "$CONC_CONTENT" -lt 2 ]]; then
    echo "[BLOCK-9b] 自我说服结论后内容为空，必须有具体路径+阻塞证据"
    ERRORS=$((ERRORS+1))
  fi
fi

# ── 10. 主观推测检测（感觉/推测/理论上伪装成结论）────────────────────────────
FEELING=$(grep -nP '感觉不行|感觉可能|感觉应该|感觉差不多|推测会|推测应该|推测可能|理论上不可行|应该不行|应该没有|应该不会' "$REPORT" || true)
if [[ -n "$FEELING" ]]; then
  echo "[BLOCK-10] 报告中存在主观推测伪装成结论："
  echo "$FEELING"
  echo "-> 结论必须基于实际执行结果，感觉/推测/理论上 = 必须去执行验证"
  ERRORS=$((ERRORS+1))
fi

# ── 结果 ───────────────────────────────────────────────────────────────────
echo ""
if [[ "$ERRORS" -gt 0 ]]; then
  echo "FAILED: ${ERRORS} 个硬阻塞未解除。禁止宣告天花板。"
  exit 1
else
  echo "PASSED: 无待字假设 | 无省略 | 头脑风暴${ROUNDS}轮 | 无空代码块"
  echo "        §12/§13代码块完整 | Q2有阻塞证据 | Q1-Q11有实质内容（Q11=RCE链）"
  echo "        跨轮综合存在 | 自我说服结论存在 | 无主观推测"
  exit 0
fi
