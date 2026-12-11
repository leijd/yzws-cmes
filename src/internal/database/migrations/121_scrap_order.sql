/* 报废单：总检/线检确认后按报废问题件自动生成；
 * 一张报废单对应一件报废品（无问题件明细时按报废汇总数生成一张）。
 * 报废单可添加补做单，补做单复用 rework_order（kind='remake'），通过 scrap_order_id 关联。 */
CREATE TABLE IF NOT EXISTS scrap_order (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  scrap_no TEXT NOT NULL,
  source_type TEXT NOT NULL CHECK(source_type IN ('final_inspection','process_inspection')),
  inspection_id TEXT,
  process_inspection_id TEXT,
  work_order_id TEXT NOT NULL,
  bundle_id TEXT NOT NULL,
  process_snapshot_id TEXT,
  process_code TEXT NOT NULL DEFAULT '',
  process_name TEXT NOT NULL DEFAULT '',
  piece_no TEXT,
  qty BIGINT NOT NULL CHECK(qty > 0),
  status TEXT NOT NULL DEFAULT 'pending',
  reason TEXT,
  created_at BIGINT NOT NULL,
  version INTEGER NOT NULL DEFAULT 1,
  updated_at BIGINT NOT NULL,
  PRIMARY KEY(tenant_id,id),
  UNIQUE(tenant_id,scrap_no)
);
ALTER TABLE rework_order ADD COLUMN IF NOT EXISTS scrap_order_id TEXT;
CREATE INDEX IF NOT EXISTS ix_scrap_order_inspection ON scrap_order(tenant_id,source_type,inspection_id,process_inspection_id);
CREATE INDEX IF NOT EXISTS ix_scrap_order_bundle ON scrap_order(tenant_id,bundle_id);
CREATE INDEX IF NOT EXISTS ix_rework_order_scrap ON rework_order(tenant_id,scrap_order_id);
COMMENT ON TABLE scrap_order IS '报废单：总检/线检确认后按报废件自动生成，可在报废单下添加补做单';
COMMENT ON COLUMN rework_order.scrap_order_id IS '来源报废单ID（kind=remake 且从报废单创建时有值）';

/* 历史已确认检验单补建报废单（ID 由检验单 ID 派生，保证两库一致） */
INSERT INTO scrap_order(tenant_id,id,scrap_no,source_type,inspection_id,process_inspection_id,work_order_id,bundle_id,qty,status,reason,created_at,version,updated_at)
SELECT tenant_id,'scrap-fi-'||id,'BF-'||upper(substr(md5(id),1,12)),'final_inspection',id,NULL,work_order_id,bundle_id,scrapped_qty,'pending','总检报废自动开单',COALESCE(created_at,0),1,COALESCE(created_at,0)
FROM final_inspection WHERE status='confirmed' AND scrapped_qty>0
AND NOT EXISTS (SELECT 1 FROM scrap_order s WHERE s.tenant_id=final_inspection.tenant_id AND s.inspection_id=final_inspection.id)
ON CONFLICT DO NOTHING;
INSERT INTO scrap_order(tenant_id,id,scrap_no,source_type,inspection_id,process_inspection_id,work_order_id,bundle_id,qty,status,reason,created_at,version,updated_at)
SELECT tenant_id,'scrap-pi-'||id,'BF-'||upper(substr(md5(id),1,12)),'process_inspection',NULL,id,work_order_id,bundle_id,scrapped_qty,'pending','线检报废自动开单',COALESCE(created_at,0),1,COALESCE(created_at,0)
FROM process_inspection WHERE status='confirmed' AND scrapped_qty>0
AND NOT EXISTS (SELECT 1 FROM scrap_order s WHERE s.tenant_id=process_inspection.tenant_id AND s.process_inspection_id=process_inspection.id)
ON CONFLICT DO NOTHING;
