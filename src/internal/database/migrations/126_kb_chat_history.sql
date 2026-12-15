/* 问题助手聊天记录：按租户 + 用户（平台端按管理员）保存，换设备登录同一账号可恢复 */
CREATE TABLE IF NOT EXISTS kb_chat_history (
  scope TEXT NOT NULL CHECK(scope IN ('tenant','platform')),
  tenant_id TEXT NOT NULL DEFAULT '',
  user_id TEXT NOT NULL,
  messages JSONB NOT NULL DEFAULT '[]'::jsonb,
  updated_at BIGINT NOT NULL,
  PRIMARY KEY (scope, tenant_id, user_id)
);
