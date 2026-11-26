-- 101_org_code_partial_unique.sql（2026-11-24 测试缺陷修复 D-01）
-- 设计 4.2：删除 org_unit 全厂统一编码唯一约束，改为按类型部分唯一索引：
--   车间/部门编码全厂唯一；产线编码同车间唯一（跨车间可重复）；班组编码同产线唯一。
-- 两库分别执行。
ALTER TABLE org_unit DROP CONSTRAINT IF EXISTS org_unit_tenant_id_code_key;

CREATE UNIQUE INDEX IF NOT EXISTS uk_org_workshop_code ON org_unit(tenant_id, code) WHERE org_type = 'workshop';
CREATE UNIQUE INDEX IF NOT EXISTS uk_org_line_code ON org_unit(tenant_id, parent_id, code) WHERE org_type = 'line';
CREATE UNIQUE INDEX IF NOT EXISTS uk_org_team_code ON org_unit(tenant_id, parent_id, code) WHERE org_type = 'team';
CREATE UNIQUE INDEX IF NOT EXISTS uk_org_department_code ON org_unit(tenant_id, code) WHERE org_type = 'department';
