package production

import (
	"context"
	"encoding/json"
	"strings"

	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

/* 报工提交后的下一步流程节点提醒（设计 C.7 流程待办）：按 workflow_badge_step 中
trigger_event='work_report.created' 的步骤定位下一步相关人（权限码或角色编码任一命中），
写站内提醒；租户未配置时回退到默认的"审核报工"节点（review:approve 持有者）。 */

type reportNextStep struct {
	Name           string
	MenuPath       string
	PermissionCode string
	RoleCodes      []string
}

func loadReportNextSteps(ctx context.Context, tx pgx.Tx, tenantID string) ([]reportNextStep, error) {
	rows, err := tx.Query(ctx, `SELECT s.name,s.menu_path,s.permission_code,s.recipient_role_codes::text
		FROM workflow_badge_step s JOIN workflow_badge_flow f ON f.tenant_id=s.tenant_id AND f.id=s.flow_id
		WHERE s.tenant_id=$1 AND f.status='active' AND s.enabled=TRUE AND s.trigger_event='work_report.created'
		ORDER BY s.sort_no,s.step_code`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	steps := []reportNextStep{}
	for rows.Next() {
		var step reportNextStep
		var rolesRaw string
		if err := rows.Scan(&step.Name, &step.MenuPath, &step.PermissionCode, &rolesRaw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(rolesRaw), &step.RoleCodes)
		steps = append(steps, step)
	}
	return steps, rows.Err()
}

/* resolveStepUserIDs 解析步骤相关人：拥有权限码的用户，或拥有任一角色编码的用户（角色在有效期内）。 */
func resolveStepUserIDs(ctx context.Context, tx pgx.Tx, tenantID string, step reportNextStep) ([]string, error) {
	now := platform.Now()
	rows, err := tx.Query(ctx, `SELECT DISTINCT u.id FROM user_account u
		JOIN user_role ur ON ur.tenant_id=u.tenant_id AND ur.user_id=u.id AND ur.valid_from<=$2 AND (ur.valid_to IS NULL OR ur.valid_to>$2)
		JOIN role r ON r.tenant_id=ur.tenant_id AND r.id=ur.role_id
		LEFT JOIN role_permission rp ON rp.tenant_id=r.tenant_id AND rp.role_id=r.id
		LEFT JOIN permission pm ON pm.tenant_id=rp.tenant_id AND pm.id=rp.permission_id AND pm.code=$3
		WHERE u.tenant_id=$1 AND u.status='active' AND ($3='' OR pm.id IS NOT NULL OR r.code = ANY($4::text[]))`,
		tenantID, now, step.PermissionCode, step.RoleCodes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

/* notifyReportNextSteps 向下一步节点相关人写站内提醒，返回实际提醒到的节点名称。 */
func notifyReportNextSteps(ctx context.Context, tx pgx.Tx, tenantID, reportID, title, body string, steps []reportNextStep) ([]string, error) {
	now := platform.Now()
	notified := []string{}
	seen := map[string]bool{}
	for _, step := range steps {
		if strings.TrimSpace(step.Name) == "" {
			continue
		}
		userIDs, err := resolveStepUserIDs(ctx, tx, tenantID, step)
		if err != nil {
			return nil, err
		}
		if len(userIDs) == 0 {
			continue
		}
		for _, userID := range userIDs {
			if seen[userID] {
				continue
			}
			seen[userID] = true
			if _, err := tx.Exec(ctx, `INSERT INTO notification(tenant_id,id,user_id,notification_type,owner_type,owner_id,title,body,created_at)
				VALUES($1,$2,$3,'report_pending_review','work_report',$4,$5,$6,$7)`, tenantID, platform.ID(), userID, reportID, title, body, now); err != nil {
				return nil, err
			}
		}
		notified = append(notified, step.Name)
	}
	return notified, nil
}
