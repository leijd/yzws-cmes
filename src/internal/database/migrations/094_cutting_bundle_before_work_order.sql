-- 裁床单先于生产工单发布：允许裁床/扎号暂时不归属工单，关联时再回填 work_order_id。
ALTER TABLE cutting_order ALTER COLUMN work_order_id DROP NOT NULL;
ALTER TABLE bundle ALTER COLUMN work_order_id DROP NOT NULL;

DO $$
BEGIN
  ALTER TABLE cutting_order DROP CONSTRAINT IF EXISTS cutting_order_tenant_id_work_order_id_fkey;
  ALTER TABLE cutting_order DROP CONSTRAINT IF EXISTS cutting_order_tenant_id_work_order_id_key;
  ALTER TABLE bundle DROP CONSTRAINT IF EXISTS bundle_tenant_id_work_order_id_bundle_no_key;
END $$;

-- PostgreSQL 唯一约束允许多个 NULL，未关联工单的裁床扎号不会互相冲突。
ALTER TABLE cutting_order ADD CONSTRAINT cutting_order_tenant_id_work_order_id_key UNIQUE (tenant_id, work_order_id);
ALTER TABLE bundle ADD CONSTRAINT bundle_tenant_id_work_order_id_bundle_no_key UNIQUE (tenant_id, work_order_id, bundle_no);
