-- 会话最近操作时间：用于滑动有效期判断（3 分钟内有操作不注销，超过 3 分钟无操作才失效）
ALTER TABLE auth_session ADD COLUMN IF NOT EXISTS last_active_at BIGINT NOT NULL DEFAULT 0;
UPDATE auth_session SET last_active_at = (EXTRACT(EPOCH FROM now()) * 1000000)::bigint
  WHERE last_active_at = 0 AND revoked_at IS NULL;
COMMENT ON COLUMN auth_session.last_active_at IS '最近用户操作时间（微秒时间戳），3 分钟无操作会话失效';

ALTER TABLE platform_session ADD COLUMN IF NOT EXISTS last_active_at BIGINT NOT NULL DEFAULT 0;
UPDATE platform_session SET last_active_at = (EXTRACT(EPOCH FROM now()) * 1000000)::bigint
  WHERE last_active_at = 0 AND revoked_at IS NULL;
COMMENT ON COLUMN platform_session.last_active_at IS '最近用户操作时间（微秒时间戳），3 分钟无操作会话失效';
