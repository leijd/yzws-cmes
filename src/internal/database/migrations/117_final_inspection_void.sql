/* 总检单作废与二次确认：
 * 待确认单直接作废；已确认单申请作废后需二次确认——
 * 有返工/报废的需所有涉及工人逐一确认，无返工报废的需经理/厂长（非申请人）确认，
 * 全部确认后自动执行作废（回滚质量分流与自动返工单）。 */
CREATE TABLE IF NOT EXISTS final_inspection_void_confirm (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  final_inspection_id TEXT NOT NULL,
  confirm_type TEXT NOT NULL CHECK(confirm_type IN ('worker','manager')),
  employee_id TEXT,
  status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','confirmed')),
  confirmed_by TEXT,
  confirmed_at BIGINT,
  created_at BIGINT NOT NULL,
  PRIMARY KEY(tenant_id,id),
  FOREIGN KEY(tenant_id,final_inspection_id) REFERENCES final_inspection(tenant_id,id)
);
COMMENT ON TABLE final_inspection_void_confirm IS '总检作废二次确认：worker=涉及工人逐一确认（employee_id 指定）；manager=经理/厂长确认（employee_id 为空，非申请人可确认）';
CREATE INDEX IF NOT EXISTS ix_fi_void_confirm_head ON final_inspection_void_confirm(tenant_id,final_inspection_id,id);

ALTER TABLE final_inspection ADD COLUMN IF NOT EXISTS void_reason TEXT;
ALTER TABLE final_inspection ADD COLUMN IF NOT EXISTS void_requested_by TEXT;
COMMENT ON COLUMN final_inspection.void_reason IS '作废原因';
COMMENT ON COLUMN final_inspection.void_requested_by IS '作废申请人（用户ID）；经理确认人不能与申请人相同';
