# 代码与最新设计文档差异清单（自动生成）

对比基准：`doc/YZWS-MES-详细设计-v0.02-003.md`

说明：以下条目在前后端代码中存在，但基准设计文档未提及（按名称全文匹配，可能有误报）。
处理方式：逐项确认后补写进设计文档；确认无需补充的勾掉即可。

## 页面（前端路由/菜单）（7 项）

- [ ] /myprofile/H03
- [ ] /orders/:id/production-monitor
- [ ] /settings/import-templates
- [ ] 库存台账（/inventory）
- [ ] 消息与会话（/notifications/A04）
- [ ] 系统设置（/settings/system）
- [ ] 返工复检（/rework/E03）

## 接口资源（后端路由 `/api/v1/<资源>`）（22 项）

- [ ] /api/v1/backup-jobs
- [ ] /api/v1/bundle-assignments
- [ ] /api/v1/bundle-labels
- [ ] /api/v1/custom-field-definitions
- [ ] /api/v1/custom-field-values
- [ ] /api/v1/export-jobs
- [ ] /api/v1/feature-settings
- [ ] /api/v1/import-jobs
- [ ] /api/v1/import-patterns
- [ ] /api/v1/import-templates
- [ ] /api/v1/material-receipt-lines
- [ ] /api/v1/notifications
- [ ] /api/v1/print-jobs
- [ ] /api/v1/print-templates
- [ ] /api/v1/printers
- [ ] /api/v1/process-definitions
- [ ] /api/v1/scenes
- [ ] /api/v1/scrap-orders
- [ ] /api/v1/sessions
- [ ] /api/v1/shipment-returns
- [ ] /api/v1/statistics
- [ ] /api/v1/tenant-ui

## 数据表（迁移脚本 `CREATE TABLE`）（25 项）

- [ ] cutting_bed_draft
- [ ] data_store_setting
- [ ] evidence_live_session
- [ ] final_inspection_defect
- [ ] final_inspection_piece
- [ ] final_inspection_void_confirm
- [ ] import_job_log
- [ ] import_template
- [ ] live_media
- [ ] live_room
- [ ] live_session
- [ ] marker_size_ratio
- [ ] material_issue_line
- [ ] platform_backup_job
- [ ] platform_restore_job
- [ ] platform_role_template_permission
- [ ] process_inspection_piece
- [ ] process_progress_projection
- [ ] product_process_edge
- [ ] reinspection_problem
- [ ] scrap_order
- [ ] style_progress_projection
- [ ] tenant_restore_job
- [ ] work_order_group_member
- [ ] work_order_group_sheet

