CREATE TABLE IF NOT EXISTS final_inspection_defect (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  final_inspection_id TEXT NOT NULL,
  bundle_id TEXT NOT NULL,
  process_snapshot_id TEXT NOT NULL,
  process_code TEXT NOT NULL DEFAULT '',
  process_name TEXT NOT NULL DEFAULT '',
  defect_qty BIGINT NOT NULL DEFAULT 0 CHECK(defect_qty>=0),
  scrapped_qty BIGINT NOT NULL DEFAULT 0 CHECK(scrapped_qty>=0),
  created_at BIGINT NOT NULL,
  PRIMARY KEY(tenant_id,id),
  UNIQUE(tenant_id,final_inspection_id,process_snapshot_id),
  FOREIGN KEY(tenant_id,final_inspection_id) REFERENCES final_inspection(tenant_id,id)
);
