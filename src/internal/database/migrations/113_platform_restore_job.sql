-- 平台级数据库恢复任务表（高风险操作，记录恢复来源、是否前置备份与执行结果）。
CREATE TABLE IF NOT EXISTS platform_restore_job (
    id TEXT NOT NULL,
    node_id TEXT NOT NULL,
    source_backup_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'running',
    pre_backup_id TEXT,
    pre_backup_skipped BOOLEAN NOT NULL DEFAULT FALSE,
    started_at BIGINT NOT NULL,
    finished_at BIGINT,
    error TEXT,
    created_by TEXT NOT NULL,
    created_node TEXT,
    version INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (id)
);
CREATE INDEX IF NOT EXISTS idx_platform_restore_job_started ON platform_restore_job(started_at DESC);
