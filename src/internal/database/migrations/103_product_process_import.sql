-- 产品工序表导入：租户内产品标识扩展、可重复工序节点、导入日志

DO $$
DECLARE
  r RECORD;
  candidate TEXT;
  suffix INT;
BEGIN
  FOR r IN
    SELECT tenant_id, id, name, rn
    FROM (
      SELECT tenant_id, id, name,
             row_number() OVER (PARTITION BY tenant_id, lower(btrim(name)) ORDER BY created_at, id) AS rn
      FROM product
    ) ranked
    WHERE rn > 1
    ORDER BY tenant_id, rn, id
  LOOP
    suffix := 1;
    LOOP
      candidate := r.name || '-v' || suffix;
      EXIT WHEN NOT EXISTS (
        SELECT 1 FROM product
        WHERE tenant_id = r.tenant_id AND lower(btrim(name)) = lower(btrim(candidate))
      );
      suffix := suffix + 1;
      IF suffix > 999 THEN
        RAISE EXCEPTION '产品名称重复过多，无法在 999 个版本内完成迁移: %', r.name;
      END IF;
    END LOOP;
    UPDATE product
       SET name = candidate,
           remark = CASE
             WHEN COALESCE(btrim(remark), '') = '' THEN '结构升级：产品名称重复，自动改名为 ' || candidate
             ELSE remark || '；结构升级：产品名称重复，自动改名为 ' || candidate
           END,
           updated_at = (extract(epoch FROM now()) * 1000)::bigint
     WHERE tenant_id = r.tenant_id AND id = r.id;
  END LOOP;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS ux_product_tenant_name ON product(tenant_id, lower(btrim(name)));

ALTER TABLE product ADD COLUMN IF NOT EXISTS short_code TEXT;
ALTER TABLE product ADD COLUMN IF NOT EXISTS source_import_job_id TEXT;
ALTER TABLE product ADD COLUMN IF NOT EXISTS source_row_no INTEGER;
CREATE INDEX IF NOT EXISTS ix_product_tenant_short_code ON product(tenant_id, short_code);

ALTER TABLE process_definition ADD COLUMN IF NOT EXISTS normalized_name TEXT;
ALTER TABLE process_definition ADD COLUMN IF NOT EXISTS source_type TEXT NOT NULL DEFAULT 'manual';
ALTER TABLE process_definition ADD COLUMN IF NOT EXISTS source_key TEXT;
UPDATE process_definition SET normalized_name = lower(btrim(name)) WHERE normalized_name IS NULL OR btrim(normalized_name) = '';
CREATE INDEX IF NOT EXISTS ix_process_definition_normalized_name ON process_definition(tenant_id, normalized_name);
CREATE UNIQUE INDEX IF NOT EXISTS ux_process_definition_import_key
  ON process_definition(tenant_id, source_key)
  WHERE source_type = 'xlsx_import' AND source_key IS NOT NULL;

ALTER TABLE product_process ADD COLUMN IF NOT EXISTS node_key TEXT;
ALTER TABLE product_process ADD COLUMN IF NOT EXISTS source_row_no INTEGER;
ALTER TABLE product_process ADD COLUMN IF NOT EXISTS source_query_code TEXT;
UPDATE product_process SET node_key = id WHERE node_key IS NULL OR btrim(node_key) = '';
ALTER TABLE product_process ALTER COLUMN node_key SET NOT NULL;
ALTER TABLE product_process DROP CONSTRAINT IF EXISTS product_process_tenant_id_product_id_product_version_process_id_key;
CREATE UNIQUE INDEX IF NOT EXISTS ux_product_process_node_key ON product_process(tenant_id, product_id, product_version, node_key);

ALTER TABLE import_job ADD COLUMN IF NOT EXISTS options JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE import_job ADD COLUMN IF NOT EXISTS updated_at BIGINT;

CREATE TABLE IF NOT EXISTS import_job_log (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  import_job_id TEXT NOT NULL,
  row_no INTEGER NOT NULL,
  entity_type TEXT NOT NULL,
  entity_id TEXT,
  action TEXT NOT NULL,
  source_value TEXT,
  final_value TEXT,
  message TEXT,
  created_at BIGINT NOT NULL,
  PRIMARY KEY(tenant_id, id)
);
CREATE INDEX IF NOT EXISTS ix_import_job_log_job ON import_job_log(tenant_id, import_job_id, row_no);

COMMENT ON COLUMN product.short_code IS '款号简称，来自产品工序表；租户内可重复';
COMMENT ON COLUMN product.source_import_job_id IS '创建该产品的导入任务';
COMMENT ON COLUMN product.source_row_no IS '创建该产品的源表行号';
COMMENT ON COLUMN process_definition.normalized_name IS '标准化工序名称，用于导入复用匹配';
COMMENT ON COLUMN process_definition.source_type IS '工序来源：manual/xlsx_import';
COMMENT ON COLUMN process_definition.source_key IS '外部来源唯一键，导入工序为名称摘要';
COMMENT ON COLUMN product_process.node_key IS '产品工序节点身份，允许同一工序在同一产品版本内出现多次';
COMMENT ON COLUMN product_process.source_row_no IS '产品工序源表行号';
COMMENT ON COLUMN product_process.source_query_code IS '源表查询码快照';
COMMENT ON TABLE import_job_log IS '导入任务逐行处理日志';
