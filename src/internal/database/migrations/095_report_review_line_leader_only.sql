-- 报工审核仅线长/组长：收回其他角色的 review:approve。
DELETE FROM platform_role_template_permission
WHERE template_id='prt-factory-manager' AND permission_code='review:approve';

DELETE FROM role_permission
WHERE permission_id IN (SELECT id FROM platform_permission WHERE code='review:approve')
  AND role_id NOT IN (SELECT id FROM role WHERE code='group_leader');

UPDATE platform_permission
SET description='线长/组长通过或驳回报工'
WHERE code='review:approve';

UPDATE workflow_badge_step
SET recipient_role_codes='["group_leader"]'
WHERE step_code='report_review';

UPDATE platform_role_template
SET name='线长/组长', description='本线派工、报工和审批'
WHERE code='group_leader';
