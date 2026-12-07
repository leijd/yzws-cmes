-- 租户级数据库备份/恢复增强：备份包包含原始附件；恢复任务表；租户管理员权限补齐。
-- 备份包内容：按租户导出的明文 JSONL（服务端解密敏感列）+ manifest + attachments/ 原始文件。
-- 恢复：仅允许从登录态租户自己的备份包恢复；恢复前强制自动备份，两库双写并重新加密敏感列。

ALTER TABLE backup_job ADD COLUMN IF NOT EXISTS attachment_count INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS tenant_restore_job (
    tenant_id TEXT NOT NULL,
    id TEXT NOT NULL,
    source_backup_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'running',
    pre_backup_id TEXT,
    restored_tables INTEGER NOT NULL DEFAULT 0,
    restored_rows BIGINT NOT NULL DEFAULT 0,
    restored_attachments INTEGER NOT NULL DEFAULT 0,
    started_at BIGINT NOT NULL,
    finished_at BIGINT,
    error TEXT,
    created_by TEXT NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS ix_tenant_restore_job_started ON tenant_restore_job(tenant_id, started_at DESC);

COMMENT ON COLUMN backup_job.includes_attachments IS '备份包是否包含本租户原始附件文件（图片/文档/音视频等，明文字节）';
COMMENT ON TABLE tenant_restore_job IS '租户级恢复任务：来源备份与前置自动备份留痕，数据仅覆盖本租户';

/* 权限目录（供角色分配界面展示；仅管理员可分配） */
INSERT INTO platform_permission(code,module,name,kind,description,admin_only,sort_no) VALUES
('backup:export','备份与恢复','备份数据导出','action','导出本租户明文数据库备份与原始附件',TRUE,120),
('backup:restore','备份与恢复','恢复数据库备份','action','从本租户备份包恢复数据库与附件，恢复前自动备份',TRUE,121)
ON CONFLICT(code) DO NOTHING;

/* 按租户补齐权限行（与 060 的幂等口径一致） */
INSERT INTO permission(tenant_id,id,code,resource,action,sensitivity,description)
SELECT t.id,'perm-'||t.id||'-backup-export','backup:export','backup','export','sensitive','明文离线备份导出（含附件）'
FROM tenant t
ON CONFLICT(tenant_id,code) DO NOTHING;
INSERT INTO permission(tenant_id,id,code,resource,action,sensitivity,description)
SELECT t.id,'perm-'||t.id||'-backup-restore','backup:restore','backup','restore','sensitive','从本租户备份恢复数据库与附件'
FROM tenant t
ON CONFLICT(tenant_id,code) DO NOTHING;

/* 租户管理员默认拥有备份/恢复能力 */
INSERT INTO role_permission(tenant_id,id,role_id,permission_id)
SELECT r.tenant_id,'rp-'||r.id||'-'||substr(md5(p.id),1,8),r.id,p.id
FROM role r JOIN permission p ON p.tenant_id=r.tenant_id
WHERE r.code='tenant_admin' AND p.code IN ('backup:export','backup:restore')
ON CONFLICT(tenant_id,role_id,permission_id) DO NOTHING;
