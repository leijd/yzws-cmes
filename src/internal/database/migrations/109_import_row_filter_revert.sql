-- 导入数据行过滤规则与导入撤销审计

ALTER TABLE import_template ADD COLUMN IF NOT EXISTS required_data_columns JSONB NOT NULL DEFAULT '[]'::jsonb;
COMMENT ON COLUMN import_template.required_data_columns IS '数据行过滤规则：列出的源字段必须有数据，否则跳过该行';

ALTER TABLE import_job ADD COLUMN IF NOT EXISTS reverted_at BIGINT;
ALTER TABLE import_job ADD COLUMN IF NOT EXISTS reverted_by TEXT;
COMMENT ON COLUMN import_job.reverted_at IS '导入撤销时间';
COMMENT ON COLUMN import_job.reverted_by IS '导入撤销人';
