-- 生产直播模块：直播间维护 + 手机推流（画面帧/视频分片/照片）服务端中转 + 多用户观看。
-- 二进制文件存服务器 AttachmentDir/live/<tenant>/<session>/ 目录，数据库只存元数据与哈希；
-- 实时画面帧仅内存中转（不落库），视频分片与照片落盘供回放与封存。
-- 权限复用巡厂与证据域：video:view 观看/开播，video:manage 维护直播间。
-- 幂等：全部 IF NOT EXISTS / ON CONFLICT DO NOTHING。

CREATE TABLE IF NOT EXISTS live_room (
  tenant_id TEXT NOT NULL REFERENCES tenant(id), id TEXT NOT NULL,
  code TEXT NOT NULL, name TEXT NOT NULL,
  bind_org_id TEXT, location_desc TEXT,
  visibility TEXT NOT NULL DEFAULT 'public' CHECK(visibility IN ('public','invite')),
  watchers JSONB NOT NULL DEFAULT '[]',          -- 邀请观看的员工/账号 ID 数组（visibility=invite 时生效）
  status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','disabled')),
  remark TEXT,
  created_at BIGINT NOT NULL, created_by TEXT NOT NULL, created_node TEXT NOT NULL,
  updated_at BIGINT NOT NULL, updated_by TEXT NOT NULL, updated_node TEXT NOT NULL,
  version BIGINT NOT NULL DEFAULT 1,
  PRIMARY KEY(tenant_id,id), UNIQUE(tenant_id,code)
);
CREATE INDEX IF NOT EXISTS ix_live_room_status ON live_room(tenant_id,status);

CREATE TABLE IF NOT EXISTS live_session (
  tenant_id TEXT NOT NULL REFERENCES tenant(id), id TEXT NOT NULL,
  room_id TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  biz_type TEXT, biz_id TEXT,                    -- 可选关联生产单据（工单/质检/发货等自由文本）
  host_user_id TEXT NOT NULL, host_employee_id TEXT, host_name TEXT NOT NULL DEFAULT '',
  started_at BIGINT NOT NULL, ended_at BIGINT,
  status TEXT NOT NULL DEFAULT 'live' CHECK(status IN ('live','ended')),
  evidence_clip_id TEXT,                          -- 结束时同步封存的证据片段（可选）
  remark TEXT,
  created_at BIGINT NOT NULL, created_by TEXT NOT NULL, created_node TEXT NOT NULL,
  updated_at BIGINT NOT NULL, updated_by TEXT NOT NULL, updated_node TEXT NOT NULL,
  version BIGINT NOT NULL DEFAULT 1,
  PRIMARY KEY(tenant_id,id),
  FOREIGN KEY(tenant_id,room_id) REFERENCES live_room(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS ix_live_session_room ON live_session(tenant_id,room_id,status,started_at);

CREATE TABLE IF NOT EXISTS live_media (
  tenant_id TEXT NOT NULL REFERENCES tenant(id), id TEXT NOT NULL,
  session_id TEXT NOT NULL,
  seq INTEGER NOT NULL CHECK(seq>=1),
  kind TEXT NOT NULL CHECK(kind IN ('video','image')),
  mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
  size_bytes BIGINT NOT NULL DEFAULT 0,
  duration_ms BIGINT,
  storage_key TEXT NOT NULL DEFAULT '',           -- 相对 AttachmentDir 的路径
  sha256 TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL, created_at BIGINT NOT NULL,
  PRIMARY KEY(tenant_id,id),
  UNIQUE(tenant_id,session_id,kind,seq),
  FOREIGN KEY(tenant_id,session_id) REFERENCES live_session(tenant_id,id)
);
CREATE INDEX IF NOT EXISTS ix_live_media_session ON live_media(tenant_id,session_id,kind,seq);

INSERT INTO platform_module(id,parent_id,module_type,code,name,path,permission_code,sort_no,created_at) VALUES
('mod-menu-live',NULL,'menu','menu.live','生产直播','/live','video:view',117,1),
('mod-live-create','mod-menu-live','button','button.live.create','维护直播间',NULL,'video:manage',118,1)
ON CONFLICT(code) DO NOTHING;
