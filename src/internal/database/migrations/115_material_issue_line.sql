/* 物料出库多明细：一张出库单可包含多条物料记录（物料、数量、规格随物料主数据）。
 * material_issue 升级为单据头（单号、日期、工单、仓库、领料人、状态），
 * 物料与数量下沉到 material_issue_line；历史单行数据迁移为一条明细。 */
CREATE TABLE IF NOT EXISTS material_issue_line (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  issue_id TEXT NOT NULL,
  material_id TEXT NOT NULL,
  qty NUMERIC(20,6) NOT NULL CHECK(qty > 0),
  unit TEXT NOT NULL,
  remark TEXT,
  created_at BIGINT NOT NULL,
  PRIMARY KEY(tenant_id,id),
  FOREIGN KEY(tenant_id,issue_id) REFERENCES material_issue(tenant_id,id),
  FOREIGN KEY(tenant_id,material_id) REFERENCES material(tenant_id,id)
);
COMMENT ON TABLE material_issue_line IS '物料出库单明细：一单多物料（物料、数量、单位、备注）';
CREATE INDEX IF NOT EXISTS ix_material_issue_line_issue ON material_issue_line(tenant_id,issue_id,id);
CREATE INDEX IF NOT EXISTS ix_material_issue_line_material ON material_issue_line(tenant_id,material_id,id);

/* 历史单行出库单迁移为一条明细（幂等：已迁移过的跳过） */
INSERT INTO material_issue_line(tenant_id,id,issue_id,material_id,qty,unit,created_at)
SELECT mi.tenant_id, mi.id || '-l1', mi.id, mi.material_id, mi.qty, mi.unit, mi.created_at
FROM material_issue mi
WHERE mi.material_id IS NOT NULL AND mi.qty IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM material_issue_line l WHERE l.tenant_id=mi.tenant_id AND l.issue_id=mi.id)
ON CONFLICT (tenant_id,id) DO NOTHING;

/* 头表物料列放宽：新单不再写单物料字段（历史行保留原值） */
ALTER TABLE material_issue ALTER COLUMN material_id DROP NOT NULL;
ALTER TABLE material_issue ALTER COLUMN qty DROP NOT NULL;
ALTER TABLE material_issue ALTER COLUMN unit DROP NOT NULL;

COMMENT ON COLUMN material_issue.material_id IS '历史单物料字段：多明细改造后新单为空，明细见 material_issue_line';
COMMENT ON COLUMN material_issue.qty IS '历史单物料字段：多明细改造后新单为空，明细见 material_issue_line';
