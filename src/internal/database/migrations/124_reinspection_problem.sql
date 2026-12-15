/* 返工/补件复检时登记的工序问题：同一问题件可登记多个工序问题，但问题件号必须为该件。 */
CREATE TABLE IF NOT EXISTS reinspection_problem (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  reinspection_id TEXT NOT NULL,
  rework_order_id TEXT NOT NULL,
  piece_no TEXT NOT NULL DEFAULT '',
  process_snapshot_id TEXT NOT NULL DEFAULT '',
  process_code TEXT NOT NULL DEFAULT '',
  process_name TEXT NOT NULL DEFAULT '',
  reason TEXT NOT NULL DEFAULT '',
  operator_employee_id TEXT,
  operator_name TEXT NOT NULL DEFAULT '',
  created_at BIGINT NOT NULL,
  PRIMARY KEY(tenant_id,id),
  FOREIGN KEY(tenant_id,reinspection_id) REFERENCES reinspection(tenant_id,id),
  FOREIGN KEY(tenant_id,rework_order_id) REFERENCES rework_order(tenant_id,id)
);
COMMENT ON TABLE reinspection_problem IS '返工复检登记的工序问题（按件记录，可多工序）';
CREATE INDEX IF NOT EXISTS ix_reinspection_problem_reinspection ON reinspection_problem(tenant_id,reinspection_id);
