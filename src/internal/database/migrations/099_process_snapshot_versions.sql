-- 工序快照版本：产品工序变更后，未开扎走新版本，已报工/已完成扎保持原版本
ALTER TABLE work_order_process_snapshot ADD COLUMN IF NOT EXISTS snapshot_version BIGINT NOT NULL DEFAULT 1;
ALTER TABLE production_task ADD COLUMN IF NOT EXISTS snapshot_version BIGINT NOT NULL DEFAULT 1;
ALTER TABLE bundle ADD COLUMN IF NOT EXISTS process_snapshot_version BIGINT NOT NULL DEFAULT 1;

ALTER TABLE work_order_process_snapshot DROP CONSTRAINT IF EXISTS work_order_process_snapshot_tenant_id_work_order_id_product_process_id_key;

CREATE UNIQUE INDEX IF NOT EXISTS ux_wops_tenant_work_order_version_process
  ON work_order_process_snapshot(tenant_id,work_order_id,snapshot_version,product_process_id);
CREATE INDEX IF NOT EXISTS ix_production_task_work_order_version
  ON production_task(tenant_id,work_order_id,snapshot_version);
CREATE INDEX IF NOT EXISTS ix_bundle_process_snapshot_version
  ON bundle(tenant_id,work_order_id,process_snapshot_version);
