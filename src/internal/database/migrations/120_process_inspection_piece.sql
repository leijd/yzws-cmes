/* 线检问题件明细：与总检表单对齐，按扎按工序登记问题件；
 * 一行 = 一个部位问题，同一问题件号多行表示同一件多部位返工。
 * 返工/报废件数按问题件号去重统计，不按行数相加。 */
CREATE TABLE IF NOT EXISTS process_inspection_piece (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  process_inspection_id TEXT NOT NULL,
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
  FOREIGN KEY(tenant_id,process_inspection_id) REFERENCES process_inspection(tenant_id,id),
  FOREIGN KEY(tenant_id,bundle_id) REFERENCES bundle(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS ix_process_inspection_piece_head ON process_inspection_piece(tenant_id,process_inspection_id,id);
COMMENT ON TABLE process_inspection_piece IS '线检问题件明细：问题件号+处置方式+问题工序+返工原因+原工序报工人；返工/报废件数按问题件号去重统计';
