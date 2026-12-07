-- 本厂系统设置（界面外观）补充边框模糊因子：与 118 的 ui_prefs 同一列，仅更新列说明
COMMENT ON COLUMN tenant_portal.ui_prefs IS '本厂界面外观偏好 JSONB：modal_border_transparency=弹出窗口边框透明度 0-100（0 完全不透明，100 完全透明）；modal_border_blur_factor=边框模糊因子 0-300（%，100 为平台默认磨砂/光晕模糊）';
