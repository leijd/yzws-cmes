/* 总检单问题件明细（参考「总检表建议这样做-2」）：
 * 总检单头一扎一张，下半区登记问题件；合格件不录入。
 * 一行 = 一个部位问题；同一问题件号多行表示同一件衣服多个部位返工。 */
CREATE TABLE IF NOT EXISTS final_inspection_piece (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  final_inspection_id TEXT NOT NULL,
  bundle_id TEXT NOT NULL,
  piece_no TEXT NOT NULL,
  disposal TEXT NOT NULL DEFAULT 'rework' CHECK(disposal IN ('rework','scrapped')),
  process_snapshot_id TEXT,
  process_code TEXT NOT NULL DEFAULT '',
  process_name TEXT NOT NULL DEFAULT '',
  reason TEXT,
  operator_employee_id TEXT,
  operator_name TEXT NOT NULL DEFAULT '',
  created_at BIGINT NOT NULL,
  PRIMARY KEY(tenant_id,id),
  FOREIGN KEY(tenant_id,final_inspection_id) REFERENCES final_inspection(tenant_id,id),
  FOREIGN KEY(tenant_id,bundle_id) REFERENCES bundle(tenant_id,id)
);
COMMENT ON TABLE final_inspection_piece IS '总检问题件明细：问题件号+处置方式+问题工序+返工原因+原工序报工人；返工/报废件数按问题件号去重统计';
CREATE INDEX IF NOT EXISTS ix_final_inspection_piece_head ON final_inspection_piece(tenant_id,final_inspection_id,id);

/* 总检单头：返工责任人（返修人，非必填） */
ALTER TABLE final_inspection ADD COLUMN IF NOT EXISTS rework_employee_id TEXT;
ALTER TABLE final_inspection ADD COLUMN IF NOT EXISTS rework_employee_name TEXT NOT NULL DEFAULT '';
COMMENT ON COLUMN final_inspection.rework_employee_id IS '返工责任人（返修人），非必填';
