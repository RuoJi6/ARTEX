# ARTEX 拆门验收实测（设计 §4 A3/A10 的运行时部分）
#
# 用法：
#   .\tools\gate_stats.ps1 -TaskID 2
#   .\tools\gate_stats.ps1 -TaskID 2 -SqlOnly       # 只在库里查，不数会话目录
#
# 输出三块：
#   1) §4 A3 结构指标：`i*/` 空目录占比（目标 < 10%）、每轮有效产出（目标 ≥ 0.5）
#   2) §4 A10 存量迁移断言（目标：blocked 材料型 intent = 0）
#   3) gate_audit 决策链 + 策略实际生效值

param(
    [Parameter(Mandatory = $true)][int]$TaskID,
    # A3 判定口径：取任务最早的 N 轮（默认 20），均值只在轮次足够时才算达标
    [int]$RoundLimit = 20,
    [switch]$SqlOnly
)

$ErrorActionPreference = 'Stop'
$pg = 'artex-postgres-1'
$root = Split-Path -Parent $PSScriptRoot
$sqlFile = Join-Path $PSScriptRoot 'gate_acceptance.sql'

if (-not (Test-Path $sqlFile)) { throw "缺少 $sqlFile" }

# 把 :task_id / :round_limit 替换成本次参数，避免用户手改文件
$sql = (Get-Content $sqlFile -Raw -Encoding utf8) `
    -replace '\\set task_id \d+', "\set task_id $TaskID" `
    -replace '\\set round_limit \d+', "\set round_limit $RoundLimit"
$sql | docker exec -i $pg sh -c 'cat > /tmp/gate_acceptance.sql; psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /tmp/gate_acceptance.sql'

if ($SqlOnly) { return }

# ── 会话目录空转率（磁盘侧，SQL 看不到）──────────────────────────────────────
$taskDir = Join-Path $root "data/tasks/$TaskID"
if (-not (Test-Path $taskDir)) {
    Write-Warning "任务目录不存在: $taskDir（容器内可能是 /app/data/tasks/$TaskID）"
    return
}
$dirs = Get-ChildItem -Path $taskDir -Directory -Filter 'i*' -ErrorAction SilentlyContinue
$empty = 0
foreach ($d in $dirs) {
    if (-not (Get-ChildItem -Path $d.FullName -Recurse -File -ErrorAction SilentlyContinue)) { $empty++ }
}
$total = @($dirs).Count
if ($total -eq 0) {
    Write-Host "任务 $TaskID 没有 i*/ 会话目录，跳过空转率统计"
} else {
    $pct = [math]::Round(100.0 * $empty / $total, 1)
    Write-Host ""
    Write-Host ("会话目录: {0} 个，其中全空 {1} 个（{2}%）—— A3 目标 < 10%" -f $total, $empty, $pct)
    if ($pct -ge 10) { Write-Warning "空转率未达标" } else { Write-Host "空转率达标" }
}
