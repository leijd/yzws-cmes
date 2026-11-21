/* 报工 → 审核报工 流程待办：新增计数来源 report_pending_review，并为每个租户
配置默认流程 report_to_review（报工节点触发 work_report.created → 审核报工节点，
相关人 = review:approve 权限持有者）。迁移 090 已建表，这里只追加默认数据。 */

COMMENT ON COLUMN workflow_badge_step.count_kind IS '待处理记录数来源：material_issue_pending_confirm / project_confirmed_pending_receipt / material_receipt_draft / report_pending_review / none';

WITH f AS (
  INSERT INTO workflow_badge_flow(tenant_id,id,code,name,status,sort_no,created_at,created_by,updated_at,updated_by)
  SELECT t.id,'wbf-'||t.id||'-report-review','report_to_review','报工到审核报工','active',30,(extract(epoch from now())*1000000)::BIGINT,'migration',(extract(epoch from now())*1000000)::BIGINT,'migration'
  FROM tenant t
  ON CONFLICT(tenant_id,code) DO NOTHING
  RETURNING tenant_id,id
), s1 AS (
  INSERT INTO workflow_badge_step(tenant_id,id,flow_id,step_code,name,menu_path,permission_code,recipient_role_codes,count_kind,trigger_event,enabled,sort_no)
  SELECT tenant_id,'wbs-'||tenant_id||'-report-done',id,'report_done','报工','','','[]','none','work_report.created',TRUE,10 FROM f
  ON CONFLICT(tenant_id,flow_id,step_code) DO NOTHING
  RETURNING tenant_id,id
), s2 AS (
  INSERT INTO workflow_badge_step(tenant_id,id,flow_id,step_code,name,menu_path,permission_code,recipient_role_codes,count_kind,trigger_event,enabled,sort_no)
  SELECT f.tenant_id,'wbs-'||f.tenant_id||'-report-review',f.id,'report_review','审核报工','/reports/D06','review:approve','["group_leader","workshop_director"]','report_pending_review','work_report.created',TRUE,20 FROM f
  ON CONFLICT(tenant_id,flow_id,step_code) DO NOTHING
  RETURNING tenant_id,id
)
INSERT INTO workflow_badge_edge(tenant_id,id,flow_id,from_step_id,to_step_id)
SELECT f.tenant_id,'wbe-'||f.tenant_id||'-report-review',f.id,s1.id,s2.id FROM f JOIN s1 ON s1.tenant_id=f.tenant_id JOIN s2 ON s2.tenant_id=f.tenant_id
ON CONFLICT(tenant_id,from_step_id,to_step_id) DO NOTHING;
