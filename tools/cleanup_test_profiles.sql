-- 清理 `go test` 打到线上库时留下的测试残留（LLM 配置 + 锁 agent）
--
-- 背景：测试用 DSN 默认指向线上库，运行 server/db 包测试会创建 llm_profiles 与
-- lock_agent / write_lock_agent 行且不清理。已观察到三批（22:08 / 22:10 / 22:22）。
--
-- 安全性：
--   1. 先整表备份到 llm_profiles_test_residue_bak（可随时恢复）
--   2. 只删名字命中测试命名模式的
--   3. 只删没有被 agents / task_llm_profiles 引用的
--
-- 用法：
--   docker exec -i artex-postgres-1 sh -c 'psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f -' < tools/cleanup_test_profiles.sql

\set ON_ERROR_STOP on
SET TIME ZONE 'Asia/Shanghai';

BEGIN;

-- 1. 备份
DROP TABLE IF EXISTS llm_profiles_test_residue_bak;
CREATE TABLE llm_profiles_test_residue_bak AS
SELECT * FROM llm_profiles
WHERE name ~ '^(t-|lock-|agent-write-lock|conversation-write-lock|bulk-list-profile|jev-task|task-chain|terminal-chain)';
\echo '备份行数:'
SELECT count(*) AS backed_up FROM llm_profiles_test_residue_bak;

-- 2. 先删测试残留 agent（它们引用了测试 profile）
\echo '待删测试 agent:'
SELECT count(*) AS test_agents FROM agents WHERE key ~ '^(lock_agent_|write_lock_agent_)';
DELETE FROM agents WHERE key ~ '^(lock_agent_|write_lock_agent_)';

-- 3. 再删未被引用的测试 profile
\echo '待删测试 profile:'
SELECT count(*) AS deletable
FROM llm_profiles p
WHERE p.name ~ '^(t-|lock-|agent-write-lock|conversation-write-lock|bulk-list-profile|jev-task|task-chain|terminal-chain)'
  AND NOT EXISTS (SELECT 1 FROM agents a WHERE a.llm_profile_id = p.id)
  AND NOT EXISTS (SELECT 1 FROM task_llm_profiles t WHERE t.profile_id = p.id);

DELETE FROM llm_profiles p
WHERE p.name ~ '^(t-|lock-|agent-write-lock|conversation-write-lock|bulk-list-profile|jev-task|task-chain|terminal-chain)'
  AND NOT EXISTS (SELECT 1 FROM agents a WHERE a.llm_profile_id = p.id)
  AND NOT EXISTS (SELECT 1 FROM task_llm_profiles t WHERE t.profile_id = p.id);

COMMIT;

\echo '剩余配置:'
SELECT id, name, format, model FROM llm_profiles ORDER BY id;
