-- 导入模板配置与层级工序号支撑

CREATE TABLE IF NOT EXISTS import_template (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  job_type TEXT NOT NULL DEFAULT 'product_process_sheet',
  description TEXT,
  sheet_name TEXT,
  header_row INTEGER NOT NULL DEFAULT 1 CHECK(header_row > 0),
  column_mapping JSONB NOT NULL DEFAULT '{}'::jsonb,
  required_columns JSONB NOT NULL DEFAULT '[]'::jsonb,
  sample_rows JSONB NOT NULL DEFAULT '[]'::jsonb,
  file_types JSONB NOT NULL DEFAULT '["xlsx"]'::jsonb,
  status TEXT NOT NULL DEFAULT 'active',
  is_default BOOLEAN NOT NULL DEFAULT FALSE,
  created_at BIGINT NOT NULL,
  created_by TEXT NOT NULL,
  created_node TEXT NOT NULL,
  updated_at BIGINT NOT NULL,
  updated_by TEXT NOT NULL,
  updated_node TEXT NOT NULL,
  version BIGINT NOT NULL DEFAULT 1,
  PRIMARY KEY(tenant_id,id),
  UNIQUE(tenant_id,code)
);

CREATE UNIQUE INDEX IF NOT EXISTS ux_import_template_default
  ON import_template(tenant_id, job_type)
  WHERE is_default = TRUE AND status = 'active';

CREATE INDEX IF NOT EXISTS ix_import_template_list
  ON import_template(tenant_id, job_type, status, name);

COMMENT ON TABLE import_template IS '租户级导入模板配置';
COMMENT ON COLUMN import_template.column_mapping IS '字段到列名/别名的映射，JSON 对象';
COMMENT ON COLUMN import_template.required_columns IS '模板必须包含的字段 key 列表';
COMMENT ON COLUMN import_template.sample_rows IS '模板下载的示例行，二维数组';
COMMENT ON COLUMN import_template.file_types IS '允许的文件扩展名，如 xlsx/xls';

ALTER TABLE import_job ADD COLUMN IF NOT EXISTS template_id TEXT;
COMMENT ON COLUMN import_job.template_id IS '本次导入使用的模板 ID';

ALTER TABLE product_process ADD COLUMN IF NOT EXISTS sequence_label TEXT;
ALTER TABLE product_process ADD COLUMN IF NOT EXISTS sort_key NUMERIC(20,6);
UPDATE product_process
   SET sequence_label = CAST(sequence_no AS TEXT),
       sort_key = CAST(sequence_no AS NUMERIC(20,6))
 WHERE sequence_label IS NULL OR btrim(sequence_label) = '' OR sort_key IS NULL;
ALTER TABLE product_process ALTER COLUMN sequence_label SET DEFAULT '';
ALTER TABLE product_process ALTER COLUMN sort_key SET DEFAULT 0;
CREATE INDEX IF NOT EXISTS ix_product_process_sort ON product_process(tenant_id, product_id, product_version, sort_key);
COMMENT ON COLUMN product_process.sequence_label IS '源表工序号文本，支持 1.1 / 1-1 等层级并行序号';
COMMENT ON COLUMN product_process.sort_key IS '拓扑排序键，数值越小越靠前';

INSERT INTO import_template(
  tenant_id, id, code, name, job_type, description, sheet_name, header_row,
  column_mapping, required_columns, sample_rows, file_types, status, is_default,
  created_at, created_by, created_node, updated_at, updated_by, updated_node
)
SELECT
  t.id,
  md5(t.id || ':PRODUCT_PROCESS_DEFAULT'),
  'PRODUCT_PROCESS_DEFAULT',
  '产品工序表默认模板',
  'product_process_sheet',
  '按款号、工序号、工序名称、单价导入产品工序路线',
  '工序表',
  1,
  '{
    "query_code": ["查询码", "query_code"],
    "product_code": ["款号", "product_code", "style_no"],
    "short_code": ["款号简称", "short_code"],
    "style_name": ["款式", "style_name"],
    "sequence_no": ["工序号", "sequence_no"],
    "process_name": ["工序名称", "process_name"],
    "unit_price": ["单价", "unit_price"],
    "description": ["工序描述", "description", "work_instruction"]
  }'::jsonb,
  '["product_code","sequence_no","process_name","unit_price"]'::jsonb,
  '[
    ["查询码", "款号", "款号简称", "款式", "工序号", "工序名称", "单价", "工序描述"],
    ["F001-1-", "DEMO001", "F001", "示例款式", "1", "四线合整件", "0.8", "示例工序描述"],
    ["F001-2-", "", "F001", "", "1.1", "冚车折压下摆", "0.26", ""],
    ["F001-3-", "", "F001", "", "1.2", "剪线", "0.1", ""]
  ]'::jsonb,
  '["xlsx","xls"]'::jsonb,
  'active',
  TRUE,
  (extract(epoch FROM now()) * 1000)::bigint,
  'migration',
  'migration',
  (extract(epoch FROM now()) * 1000)::bigint,
  'migration',
  'migration'
FROM tenant t
ON CONFLICT (tenant_id, code) DO NOTHING;
