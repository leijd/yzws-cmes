-- 导入报告证据文件

ALTER TABLE import_job ADD COLUMN IF NOT EXISTS evidence_attachment_id TEXT;
COMMENT ON COLUMN import_job.evidence_attachment_id IS '导入报告证据文件，首列为导入状态';
