-- 本厂系统设置（界面外观）：弹出窗口边框透明度等，仅租户管理员可修改（设计见「系统设置」页）
ALTER TABLE tenant_portal ADD COLUMN IF NOT EXISTS ui_prefs JSONB;
COMMENT ON COLUMN tenant_portal.ui_prefs IS '本厂界面外观偏好 JSONB：modal_border_transparency=弹出窗口边框透明度 0-100（0 完全不透明，100 完全透明）';
