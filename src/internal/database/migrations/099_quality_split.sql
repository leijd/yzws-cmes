-- C.5.3 质量分流：返工、补做与缺件流转
-- 一扎按质量状态拆分量：合格在流/返工中/补做中/缺件/报废，恒等式 扎件数 = 各分量之和

-- 扎：缺件字段（补做补不了时由主管级转缺件，扎可继续流转）
ALTER TABLE bundle ADD COLUMN IF NOT EXISTS shortage_qty BIGINT NOT NULL DEFAULT 0 CHECK(shortage_qty>=0);
ALTER TABLE bundle ADD COLUMN IF NOT EXISTS shortage_reason TEXT;
ALTER TABLE bundle ADD COLUMN IF NOT EXISTS shortage_closed_at BIGINT;
COMMENT ON COLUMN bundle.shortage_qty IS '累计转缺件数量（报废补不了，主管级确认转缺件）';
COMMENT ON COLUMN bundle.shortage_reason IS '最近一次转缺件原因';
COMMENT ON COLUMN bundle.shortage_closed_at IS '最近一次转缺件时间';

-- 返工单：区分返工/补做，并记录来源单据
ALTER TABLE rework_order ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'rework';
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conname = 'rework_order_kind_check'
  ) THEN
    ALTER TABLE rework_order ADD CONSTRAINT rework_order_kind_check CHECK(kind IN ('rework','remake'));
  END IF;
END $$;
ALTER TABLE rework_order ADD COLUMN IF NOT EXISTS origin_type TEXT;
ALTER TABLE rework_order ADD COLUMN IF NOT EXISTS origin_id TEXT;
COMMENT ON COLUMN rework_order.kind IS 'rework 返工（次品修复）；remake 补做（报废重做）';
COMMENT ON COLUMN rework_order.origin_type IS '来源单据类型：final_inspection/process_inspection';
COMMENT ON COLUMN rework_order.origin_id IS '来源单据ID';

-- 分量台账：一扎的合格在流/返工中/补做中/缺件/报废数量流水，in 增加 / out 减少
CREATE TABLE IF NOT EXISTS bundle_quality_split (
  tenant_id TEXT NOT NULL REFERENCES tenant(id),
  id TEXT NOT NULL,
  bundle_id TEXT NOT NULL,
  quality_state TEXT NOT NULL CHECK(quality_state IN ('normal','rework','remake','shortage','scrapped')),
  direction TEXT NOT NULL CHECK(direction IN ('in','out')),
  qty BIGINT NOT NULL CHECK(qty>0),
  process_snapshot_id TEXT,
  source_type TEXT,
  source_id TEXT,
  status TEXT NOT NULL DEFAULT 'open' CHECK(status IN ('open','closed')),
  remark TEXT,
  created_at BIGINT NOT NULL,
  created_by TEXT NOT NULL,
  created_node TEXT NOT NULL,
  PRIMARY KEY(tenant_id,id),
  FOREIGN KEY(tenant_id,bundle_id) REFERENCES bundle(tenant_id,id)
);
COMMENT ON TABLE bundle_quality_split IS '扎质量分量台账：按质量状态记录数量进出流水，分量=sum(in)-sum(out)';
COMMENT ON COLUMN bundle_quality_split.quality_state IS 'normal 合格在流；rework 返工中；remake 补做中；shortage 缺件；scrapped 报废';
CREATE INDEX IF NOT EXISTS ix_bundle_quality_split_bundle ON bundle_quality_split(tenant_id,bundle_id,quality_state);
