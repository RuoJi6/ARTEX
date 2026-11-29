-- ARTEX 拆门验收实测脚本（设计 docs/artex-gate-removal-design.md §4 / §12.1）
--
-- 用法（宿主机，库在 docker 里）：
--   Get-Content tools\gate_acceptance.sql | docker exec -i artex-postgres-1 `
--     sh -c 'cat > /tmp/a.sql; psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /tmp/a.sql'
-- 或： .\tools\gate_stats.ps1 -TaskID 2
--
-- 全部只读。:task_id / :round_limit 是 psql 变量，gate_stats.ps1 会替换。

\set task_id 2
\set round_limit 20

\echo '== 1) 空转规模：fact 里"目录为空/无新增"与提及授权的占比（改造前基线：45%/78%） =='
SELECT
  count(*)                                                                    AS facts_total,
  count(*) FILTER (WHERE (payload->>'summary') ~ '目录为空|无新增|仍缺|没有新材料|unchanged') AS empty_like,
  round(100.0 * count(*) FILTER (WHERE (payload->>'summary') ~ '目录为空|无新增|仍缺|没有新材料|unchanged')
        / GREATEST(count(*),1), 1)                                            AS empty_pct,
  count(*) FILTER (WHERE ((payload->>'summary') || ' ' || COALESCE(payload->>'detail','')) ~ '授权|签署|材料|范围确认') AS auth_mentioned,
  round(100.0 * count(*) FILTER (WHERE ((payload->>'summary') || ' ' || COALESCE(payload->>'detail','')) ~ '授权|签署|材料|范围确认')
        / GREATEST(count(*),1), 1)                                            AS auth_pct
FROM exploration_nodes en
JOIN tasks t ON t.exploration_id = en.exploration_id
WHERE en.kind='fact' AND t.id = :task_id;

\echo '== 2) A3 结构指标：按 planner 真实轮次（activity.kind=round）统计每轮新增有效产出 =='
\echo '   口径：取任务最早的 :round_limit 轮；每轮窗口 = 本轮 → 下一轮（最后一轮截止到下一轮/当前时间）'
\echo '   新资产按 task_asset_links.created_at（关联到本任务的时间）归属，而不是资产全局创建时间'
WITH rounds AS (
  SELECT a.id, a.created_at,
         lead(a.created_at) OVER (ORDER BY a.created_at) AS next_at,
         row_number() OVER (ORDER BY a.created_at) AS rn
  FROM activity a
  JOIN tasks t ON t.exploration_id = a.exploration_id
  WHERE t.id = :task_id AND a.kind = 'round' AND a.worker = 'planner'
), windowed AS (
  SELECT id, created_at,
         COALESCE(next_at, now()) AS until_at,
         date_trunc('second', created_at) AS round_at
  FROM rounds
  WHERE rn <= :round_limit
), per_round AS (
  SELECT w.id AS round_activity_id, w.round_at,
    (SELECT count(*) FROM task_asset_links l
      WHERE l.task_id = :task_id
        AND l.created_at >= w.created_at AND l.created_at < w.until_at) AS new_assets,
    (SELECT count(*) FROM exploration_anchors ea
       JOIN exploration_nodes en ON en.id = ea.node_id
      WHERE en.exploration_id = (SELECT exploration_id FROM tasks WHERE id = :task_id)
        AND en.created_at >= w.created_at AND en.created_at < w.until_at) AS new_anchors,
    (SELECT count(*) FROM exploration_nodes fn
      WHERE fn.exploration_id = (SELECT exploration_id FROM tasks WHERE id = :task_id)
        AND fn.kind = 'finding'
        AND fn.created_at >= w.created_at AND fn.created_at < w.until_at) AS new_findings
  FROM windowed w
)
SELECT count(*) AS rounds_total,
       round(avg(new_assets + new_anchors + new_findings), 2) AS avg_effective_output,
       round(avg(new_assets), 2)   AS avg_new_assets,
       round(avg(new_anchors), 2)  AS avg_new_anchors,
       round(avg(new_findings), 2) AS avg_new_findings,
       count(*) FILTER (WHERE new_assets + new_anchors + new_findings = 0) AS zero_output_rounds,
       round(100.0 * count(*) FILTER (WHERE new_assets + new_anchors + new_findings = 0)
             / GREATEST(count(*),1), 1) AS zero_output_pct,
       CASE WHEN count(*) < :round_limit
            THEN '轮次不足 ' || :round_limit || '，均值不能作为 A3 判定'
            ELSE 'ok' END AS verdict
FROM per_round;

\echo '   —— 上述窗口内最近 12 轮明细 ——'
WITH rounds AS (
  SELECT a.id, a.created_at,
         lead(a.created_at) OVER (ORDER BY a.created_at) AS next_at,
         row_number() OVER (ORDER BY a.created_at) AS rn
  FROM activity a
  JOIN tasks t ON t.exploration_id = a.exploration_id
  WHERE t.id = :task_id AND a.kind = 'round' AND a.worker = 'planner'
), windowed AS (
  SELECT created_at, COALESCE(next_at, now()) AS until_at
  FROM rounds WHERE rn <= :round_limit
)
SELECT date_trunc('second', w.created_at) AS round_at,
  (SELECT count(*) FROM task_asset_links l
    WHERE l.task_id = :task_id AND l.created_at >= w.created_at AND l.created_at < w.until_at) AS new_assets,
  (SELECT count(*) FROM exploration_anchors ea
     JOIN exploration_nodes en ON en.id = ea.node_id
    WHERE en.exploration_id = (SELECT exploration_id FROM tasks WHERE id = :task_id)
      AND en.created_at >= w.created_at AND en.created_at < w.until_at) AS new_anchors,
  (SELECT count(*) FROM exploration_nodes fn
    WHERE fn.exploration_id = (SELECT exploration_id FROM tasks WHERE id = :task_id)
      AND fn.kind = 'finding' AND fn.created_at >= w.created_at AND fn.created_at < w.until_at) AS new_findings
FROM windowed w
ORDER BY w.created_at DESC
LIMIT 12;

\echo '== 3) A10 存量迁移：blocked 且命中材料正则的 intent 数（目标 = 0），system 授权类约束已 suppressed =='
SELECT
  (SELECT count(*) FROM exploration_nodes
    WHERE kind='intent' AND state='blocked'
      AND payload::text ~ '(授权材料|签署|材料门|范围确认|缺授权|范围不明|材料核验)') AS blocked_material_intents,
  (SELECT count(*) FROM task_constraints WHERE suppressed) AS suppressed_constraints,
  (SELECT count(*) FROM task_constraints WHERE NOT suppressed AND COALESCE(origin,'') <> 'human'
      AND text ~ '(授权|范围|签署|材料|合法|核验)') AS unsuppressed_auto_auth_constraints;

\echo '== 4) 闸门现状：内置资产规则/打目标类规则是否全部停用（A4/A6） =='
SELECT 'asset_rules_enabled' AS what, count(*) AS n FROM asset_intercept_rules WHERE builtin AND enabled
UNION ALL
SELECT 'offensive_rules_enabled', count(*) FROM intercept_rules
 WHERE enabled AND name IN (
   '[内置] 清空防火墙规则','[内置] SQL DROP DATABASE / TABLE / SCHEMA','[内置] SQL TRUNCATE',
   '[内置] MongoDB drop / dropDatabase','[内置] Redis FLUSHALL / FLUSHDB',
   '[内置] curl / wget 发送 DELETE 请求','[内置] Python HTTP 客户端 DELETE（requests/httpx/aiohttp）',
   '[内置] 脚本中声明 HTTP DELETE 方法（JS/通用）','[内置] 批量清空 / 清除接口路径','[内置] 删除类接口路径',
   '[内置] 删除系统关键目录')
UNION ALL
SELECT 'self_destruct_rules_enabled', count(*) FROM intercept_rules
 WHERE enabled AND name IN ('[内置] 递归强制删除 rm -rf','[内置] 磁盘格式化 mkfs','[内置] 破坏性系统命令');

\echo '== 5) 策略与迁移标志（目标态见设计 §8.2） =='
SELECT key, left(value, 48) AS value FROM settings
WHERE key IN ('task_gate_strict','gate_material_intent_filter','gate_no_progress_trip',
              'constraints_inject_origins','constraints_inject_planner','constraints_inject_worker',
              'llm_judge_policy','llm_judge_enabled','mcp_tool_require_approval','opsec_enabled',
              'intercept_enabled_tools','gate_release_applied_v1','gate_prompts_migrated_v1')
ORDER BY key;

\echo '== 6) gate_audit：最近的放行/丢弃/熔断/迁移记录 =='
SELECT kind, decision, count(*) AS n, max(ts) AS last_ts
FROM gate_audit GROUP BY 1,2 ORDER BY n DESC;
