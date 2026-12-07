-- 平台级数据库备份任务表（平台管理员触发，双库完整逻辑备份）。
-- 与租户级 backup_job 区分：本表无 tenant_id，记录平台全库备份任务。
CREATE TABLE IF NOT EXISTS platform_backup_job (
    id TEXT NOT NULL,
    node_id TEXT NOT NULL,
    backup_type TEXT NOT NULL DEFAULT 'full',
    status TEXT NOT NULL DEFAULT 'running',
    storage_key TEXT,
    manifest_sha256 TEXT,
    includes_attachments BOOLEAN NOT NULL DEFAULT FALSE,
    source_db TEXT,
    started_at BIGINT NOT NULL,
    finished_at BIGINT,
    error TEXT,
    created_by TEXT NOT NULL,
    created_node TEXT,
    version INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (id)
);
CREATE INDEX IF NOT EXISTS idx_platform_backup_job_started ON platform_backup_job(started_at DESC);
