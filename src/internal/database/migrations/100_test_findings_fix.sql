-- 100_test_findings_fix.sql（2026-11-24 测试缺陷修复）
-- D-02: employee_skill 缺审计公共列，工人建档携带工序专长时插入失败（SQLSTATE 42703）。
-- 按设计 4.1 公共列约定补齐（两库分别执行；sec 库同结构，无加密列）。
ALTER TABLE employee_skill ADD COLUMN IF NOT EXISTS created_by TEXT;
ALTER TABLE employee_skill ADD COLUMN IF NOT EXISTS created_node TEXT;
ALTER TABLE employee_skill ADD COLUMN IF NOT EXISTS updated_by TEXT;
ALTER TABLE employee_skill ADD COLUMN IF NOT EXISTS updated_node TEXT;
ALTER TABLE employee_skill ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 1;

UPDATE employee_skill SET created_by = '' WHERE created_by IS NULL;
UPDATE employee_skill SET created_node = '' WHERE created_node IS NULL;
UPDATE employee_skill SET updated_by = created_by WHERE updated_by IS NULL;
UPDATE employee_skill SET updated_node = created_node WHERE updated_node IS NULL;
