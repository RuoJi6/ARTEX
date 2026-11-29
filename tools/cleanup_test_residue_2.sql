-- 清理第二批测试残留（时间窗 2026-11-29 22:07:59 ~ 22:23:03）
--
-- 判定依据：这些行的创建时间全部落在三次 `go test` 运行窗口内，且
-- findings / finding_cases 的 task_id 全为 NULL（真实任务 1/2/4/389 名下一个都没有）。
--
-- 先整表备份到 *_bak_1130，再按外键顺序删除。失败会整事务回滚。
\set ON_ERROR_STOP on
SET TIME ZONE 'Asia/Shanghai';

BEGIN;

-- ---------- 备份 ----------
DROP TABLE IF EXISTS bak_1130_findings;
CREATE TABLE bak_1130_findings AS SELECT * FROM findings;
DROP TABLE IF EXISTS bak_1130_finding_cases;
CREATE TABLE bak_1130_finding_cases AS SELECT * FROM finding_cases;
DROP TABLE IF EXISTS bak_1130_conversations;
CREATE TABLE bak_1130_conversations AS SELECT * FROM conversations;
DROP TABLE IF EXISTS bak_1130_companies;
CREATE TABLE bak_1130_companies AS SELECT * FROM companies;
DROP TABLE IF EXISTS bak_1130_company_scope;
CREATE TABLE bak_1130_company_scope AS SELECT * FROM company_scope;

\echo '备份完成，开始清理'

-- ---------- 漏洞相关 ----------
DELETE FROM notification_events
WHERE finding_id IN (SELECT id FROM findings WHERE task_id IS NULL);

DELETE FROM finding_case_events
WHERE case_id IN (SELECT id FROM finding_cases WHERE task_id IS NULL);

DELETE FROM finding_case_members
WHERE case_id IN (SELECT id FROM finding_cases WHERE task_id IS NULL);

DELETE FROM finding_case_suggestions
WHERE task_id IS NULL
   OR left_id  IN (SELECT id FROM findings WHERE task_id IS NULL)
   OR right_id IN (SELECT id FROM findings WHERE task_id IS NULL);

DELETE FROM finding_case_blocks
WHERE left_id  IN (SELECT id FROM finding_cases WHERE task_id IS NULL)
   OR right_id IN (SELECT id FROM finding_cases WHERE task_id IS NULL);

DELETE FROM finding_case_review_runs WHERE task_id IS NULL;

DELETE FROM finding_retests
WHERE finding_id IN (SELECT id FROM findings WHERE task_id IS NULL);

DELETE FROM finding_cases WHERE task_id IS NULL;
DELETE FROM findings     WHERE task_id IS NULL;

-- ---------- 会话 ----------
DELETE FROM conversation_activities
WHERE conversation_id IN (SELECT id FROM conversations);

DELETE FROM conversations;

-- ---------- 企业 ----------
DELETE FROM company_scope WHERE company_id IN (SELECT id FROM companies);
DELETE FROM companies;

COMMIT;

\echo '=== 清理后 ==='
SELECT 'findings' AS t, count(*) FROM findings
UNION ALL SELECT 'finding_cases', count(*) FROM finding_cases
UNION ALL SELECT 'conversations', count(*) FROM conversations
UNION ALL SELECT 'companies', count(*) FROM companies
UNION ALL SELECT 'company_scope', count(*) FROM company_scope
UNION ALL SELECT 'notification_events', count(*) FROM notification_events;
