# 提示词快照 / 恢复（防"另一个窗口把库清了"）
#
# 用法：
#   .\tools\prompts_snapshot.ps1                 # 只导出：快照 planner + worker 到 data/prompts/snapshots/
#   .\tools\prompts_snapshot.ps1 -Restore data\prompts\snapshots\20261129-2235-planner.txt -Agent planner [-Yes]
#
# 恢复走 SQL 直写（不依赖 API 与 JWT）：插入新版本 + 指向它，与 SavePrompt 语义一致。
# 安全约定：默认只导出；-Restore 必须显式给出，且推库前会打印当前库版本与快照的 diff，
# 并要求确认（-Yes 跳过确认，供脚本化调用）。

param(
    [string]$Agent = "",
    [string]$Restore = "",
    [switch]$Yes
)

$ErrorActionPreference = 'Stop'
$pg = 'artex-postgres-1'
$root = Split-Path -Parent $PSScriptRoot

function Invoke-Psql([string]$sql, [string]$db = '') {
    $dbArg = if ($db) { "-d $db" } else { '-d "$POSTGRES_DB"' }
    $sql | docker exec -i $pg sh -c "cat > /tmp/ps.sql; psql -X -U `$POSTGRES_USER $dbArg -At -f /tmp/ps.sql"
}

if ($Restore) {
    if (-not $Agent) { throw "-Restore 需要同时给 -Agent planner|worker" }
    if (-not (Test-Path $Restore)) { throw "文件不存在: $Restore" }
    $body = Get-Content $Restore -Raw -Encoding utf8
    # 推库前先打印 diff：当前库版本 vs 快照（长度 + 逐行差异计数），并要求确认。
    $curTmp = Join-Path ([System.IO.Path]::GetTempPath()) "artex-cur-$Agent.txt"
    $q = "SELECT p.template_text FROM agents a JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.key='$Agent';"
    $q | docker exec -i $pg sh -c "cat > /tmp/qs.sql; psql -X -U `$POSTGRES_USER -d `$POSTGRES_DB -At -f /tmp/qs.sql > /tmp/cur_$Agent.txt"
    docker cp "${pg}:/tmp/cur_$Agent.txt" $curTmp 2>$null | Out-Null
    $curText = if (Test-Path $curTmp) { Get-Content $curTmp -Raw -Encoding utf8 } else { "" }
    $curLines = @($curText -split "`r?`n")
    $newLines = @($body -split "`r?`n")
    $diff = 0
    $max = [Math]::Max($curLines.Count, $newLines.Count)
    for ($i = 0; $i -lt $max; $i++) {
        $a = if ($i -lt $curLines.Count) { $curLines[$i] } else { "" }
        $b = if ($i -lt $newLines.Count) { $newLines[$i] } else { "" }
        if ($a -ne $b) { $diff++ }
    }
    Write-Host ""
    Write-Host "=== 即将覆盖 agent=$Agent ==="
    Write-Host ("当前库版本: {0} 字节 / {1} 行" -f $curText.Length, $curLines.Count)
    Write-Host ("快照文件  : {0} 字节 / {1} 行" -f $body.Length, $newLines.Count)
    Write-Host ("差异行数  : {0} / {1}" -f $diff, $max)
    if (-not $Yes) {
        $ans = Read-Host "确认把快照推入库并切换当前版本？(yes/N)"
        if ($ans -ne "yes") { Write-Host "已取消，未改动数据库。"; return }
    }
    $tmp = [System.IO.Path]::GetTempFileName()
    [System.IO.File]::WriteAllText($tmp, $body, (New-Object System.Text.UTF8Encoding($false)))
    docker cp $tmp "${pg}:/tmp/restore.txt" | Out-Null
    Remove-Item -Force $tmp
    $sql = @"
BEGIN;
WITH a AS (SELECT id FROM agents WHERE key='$Agent'),
ins AS (
  INSERT INTO agent_prompts(agent_id, version, template_text, note, updated_by)
  SELECT a.id, (SELECT COALESCE(max(version),0)+1 FROM agent_prompts WHERE agent_id=a.id),
         pg_read_file('/tmp/restore.txt'), 'restore from snapshot', 'restore'
  FROM a RETURNING id, agent_id
)
UPDATE agents SET current_prompt_id = ins.id FROM ins WHERE agents.id = ins.agent_id;
COMMIT;
"@
    Invoke-Psql $sql
    Write-Host "已恢复 $Agent ← $Restore"
    Invoke-Psql "SELECT a.key, p.version, length(p.template_text) FROM agents a JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.key='$Agent';"
    return
}

$stamp = Get-Date -Format 'yyyyMMdd-HHmm'
$dir = Join-Path $root 'data/prompts/snapshots'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
foreach ($a in @('planner', 'worker')) {
    $q = "SELECT p.template_text FROM agents a JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.key='$a';"
    $q | docker exec -i $pg sh -c "cat > /tmp/qs.sql; psql -X -U `$POSTGRES_USER -d `$POSTGRES_DB -At -f /tmp/qs.sql > /tmp/snap_$a.txt"
    $dst = Join-Path $dir "$stamp-$a.txt"
    docker cp "${pg}:/tmp/snap_$a.txt" $dst | Out-Null
    $len = (Get-Item $dst).Length
    if ($len -lt 100) { Write-Warning "$a 快照只有 $len 字节，库里的提示词可能已经是空的！" }
    else { Write-Host "snapshot $a -> $dst ($len bytes)" }
}
