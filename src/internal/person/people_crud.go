package person

import (
	"fmt"
	"net/http"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"clothp/internal/seccrypto"
	"github.com/jackc/pgx/v5"
)

var employeeEditableColumns = map[string]string{
	"person_type": "person_type", "name": "name", "gender": "gender", "position": "position", "remark": "remark", "hire_date": "hire_date",
	"phone": "phone", "id_card_no": "id_card_no", "address": "address",
	"bank_card": "bank_card", "bank_name": "bank_name",
	"emergency_contact": "emergency_contact", "emergency_phone": "emergency_phone",
}

var employeeSensitiveColumns = map[string]bool{
	"phone": true, "id_card_no": true, "address": true,
	"bank_card": true, "bank_name": true, "emergency_contact": true, "emergency_phone": true,
}

/* 这些是员工账号/档案附属数据，删除员工时一并清理，不算“参与业务”。 */
var employeeCompanionTables = map[string]bool{
	"user_account": true, "employee_skill": true, "employee_org_binding": true, "sensitive_view_request": true,
}

func mapStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

func mapInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		var n int64
		_, _ = fmt.Sscan(x, &n)
		return n
	default:
		return 0
	}
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func registerPeopleCRUD(api *httpapi.API) {
	api.Handle("GET /api/v1/people/{id}", "identity:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		ctx := r.Context()
		employeeID := r.PathValue("id")
		var item map[string]any
		err := api.DB.QueryRow(ctx, `SELECT row_to_json(t) FROM (SELECT * FROM employee WHERE tenant_id=$1 AND id=$2) t`, p.TenantID, employeeID).Scan(&item)
		if err == pgx.ErrNoRows {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "人员不存在")
		}
		if err != nil {
			return err
		}
		rowCrypto := dualwrite.NewRowCrypto(api.Crypto)
		if rowCrypto.Enabled() {
			item, err = rowCrypto.FromSecure(ctx, p.TenantID, "employee", employeeID, item)
			if err != nil {
				return err
			}
		}
		var accountID, loginName string
		err = api.DB.QueryRow(ctx, `SELECT COALESCE(a.id,''),COALESCE(a.login_name,'') FROM user_account a WHERE a.tenant_id=$1 AND a.employee_id=$2`, p.TenantID, employeeID).Scan(&accountID, &loginName)
		if err != nil && err != pgx.ErrNoRows {
			return err
		}
		roleIDs := []string{}
		if accountID != "" {
			rows, qerr := api.DB.Query(ctx, `SELECT role_id FROM user_role WHERE tenant_id=$1 AND user_id=$2 AND valid_to IS NULL`, p.TenantID, accountID)
			if qerr != nil {
				return qerr
			}
			for rows.Next() {
				var roleID string
				if err = rows.Scan(&roleID); err != nil {
					rows.Close()
					return err
				}
				roleIDs = append(roleIDs, roleID)
			}
			rows.Close()
		}
		skillIDs := []string{}
		if mapStr(item["person_type"]) == "worker" {
			skillRows, qerr := api.DB.Query(ctx, `SELECT process_id FROM employee_skill WHERE tenant_id=$1 AND employee_id=$2`, p.TenantID, employeeID)
			if qerr != nil {
				return qerr
			}
			for skillRows.Next() {
				var processID string
				if err = skillRows.Scan(&processID); err != nil {
					skillRows.Close()
					return err
				}
				skillIDs = append(skillIDs, processID)
			}
			skillRows.Close()
		}
		item["account_id"] = accountID
		item["login_name"] = loginName
		item["role_ids"] = roleIDs
		item["skill_process_ids"] = skillIDs
		return httpapi.JSON(w, http.StatusOK, item)
	})

	api.Handle("PATCH /api/v1/people/{id}", "identity:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		ctx := r.Context()
		employeeID := r.PathValue("id")
		var in map[string]any
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		var version int64
		if err := api.DB.QueryRow(ctx, `SELECT version FROM employee WHERE tenant_id=$1 AND id=$2`, p.TenantID, employeeID).Scan(&version); err != nil {
			if err == pgx.ErrNoRows {
				return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "人员不存在")
			}
			return err
		}
		if want := mapInt64(in["version"]); want != 0 && want != version {
			return httpapi.Error(http.StatusConflict, "VERSION_CONFLICT", "人员信息已变更，请刷新后重试")
		}
		if pt, ok := in["person_type"]; ok {
			ptype := mapStr(pt)
			if ptype != "worker" && ptype != "manager" {
				return httpapi.Error(http.StatusBadRequest, "INVALID_PERSON_TYPE", "人员类型只能是工人或管理人员")
			}
		}

		plainValues := map[string]any{}
		secureValues := map[string]any{}
		if phoneRaw, ok := in["phone"]; ok {
			phone := seccrypto.NormalizePhone(mapStr(phoneRaw))
			plainValues["phone"] = phone
			secureValues["phone"] = phone
			phoneHash, err := api.Crypto.PhoneHash(ctx, p.TenantID, "employee.phone", phone)
			if err != nil {
				return err
			}
			var dup bool
			if err = api.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employee WHERE tenant_id=$1 AND phone_hash=$2 AND id!=$3)`, p.TenantID, phoneHash, employeeID).Scan(&dup); err != nil {
				return err
			}
			if dup {
				return httpapi.Error(http.StatusConflict, "DUPLICATE_PHONE", "该手机号已被本厂其他人员使用")
			}
			plainValues["phone_hash"] = phoneHash
			secureValues["phone_hash"] = phoneHash
		}
		for key, column := range employeeEditableColumns {
			if key == "phone" {
				continue
			}
			value, ok := in[key]
			if !ok {
				continue
			}
			plainValues[column] = value
			secureValues[column] = value
		}
		if len(plainValues) == 0 {
			return httpapi.Error(http.StatusBadRequest, "NO_CHANGES", "没有可保存的字段")
		}
		rowCrypto := dualwrite.NewRowCrypto(api.Crypto)
		if rowCrypto.Enabled() {
			toEncrypt := map[string]any{}
			for col, value := range secureValues {
				if employeeSensitiveColumns[col] || col == "phone" {
					toEncrypt[col] = value
				}
			}
			if len(toEncrypt) > 0 {
				encrypted, err := rowCrypto.ForSecure(ctx, p.TenantID, "employee", employeeID, toEncrypt)
				if err != nil {
					return err
				}
				for col := range toEncrypt {
					secureValues[col] = strOf(encrypted[col], mapStr(toEncrypt[col]))
				}
			}
		}

		now := platform.Now()
		buildSet := func(values map[string]any) (string, []any) {
			args := []any{p.TenantID, employeeID}
			sets := []string{}
			for col, value := range values {
				args = append(args, value)
				sets = append(sets, col+"=$"+fmt.Sprint(len(args)))
			}
			base := len(args)
			args = append(args, now, p.UserID, api.Config.NodeID, version)
			sets = append(sets,
				"updated_at=$"+fmt.Sprint(base+1),
				"updated_by=$"+fmt.Sprint(base+2),
				"updated_node=$"+fmt.Sprint(base+3),
				"version=version+1",
			)
			return strings.Join(sets, ","), args
		}
		plainSet, plainArgs := buildSet(plainValues)
		secureSet, secureArgs := buildSet(secureValues)
		plainSQL := "UPDATE employee SET " + plainSet + " WHERE tenant_id=$1 AND id=$2 AND version=$" + fmt.Sprint(len(plainArgs))
		secureSQL := "UPDATE employee SET " + secureSet + " WHERE tenant_id=$1 AND id=$2 AND version=$" + fmt.Sprint(len(secureArgs))

		roleIDs, hasRoles := in["role_ids"]
		skillIDs, hasSkills := in["skill_process_ids"]
		var accountID string
		_ = api.DB.QueryRow(ctx, `SELECT COALESCE(id,'') FROM user_account WHERE tenant_id=$1 AND employee_id=$2`, p.TenantID, employeeID).Scan(&accountID)

		err := withTx(ctx, api, p.TenantID, "employee", employeeID, func(tx *dualwrite.Tx) error {
			affected, err := dualwrite.ExecBothPairResult(ctx, tx, plainSQL, secureSQL, plainArgs, secureArgs)
			if err != nil {
				return err
			}
			if affected == 0 {
				return httpapi.Error(http.StatusConflict, "VERSION_CONFLICT", "人员信息已变更，请刷新后重试")
			}
			if hasRoles && accountID != "" {
				ids := []string{}
				if raw, ok := roleIDs.([]any); ok {
					for _, v := range raw {
						ids = append(ids, mapStr(v))
					}
				}
				if err := execTwo(ctx, tx, `DELETE FROM user_role WHERE tenant_id=$1 AND user_id=$2`, p.TenantID, accountID); err != nil {
					return err
				}
				for _, roleID := range ids {
					if roleID == "" {
						continue
					}
					if err := execTwo(ctx, tx, `INSERT INTO user_role(tenant_id,id,user_id,role_id,valid_from,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$5,$5)`,
						p.TenantID, platform.ID(), accountID, roleID, now); err != nil {
						return err
					}
				}
			}
			if hasSkills {
				ids := []string{}
				if raw, ok := skillIDs.([]any); ok {
					for _, v := range raw {
						ids = append(ids, mapStr(v))
					}
				}
				if err := execTwo(ctx, tx, `DELETE FROM employee_skill WHERE tenant_id=$1 AND employee_id=$2`, p.TenantID, employeeID); err != nil {
					return err
				}
				for _, processID := range ids {
					if processID == "" {
						continue
					}
					if err := execTwo(ctx, tx, `INSERT INTO employee_skill(tenant_id,id,employee_id,process_id,created_at,updated_at,created_by,created_node,version)
						VALUES($1,$2,$3,$4,$5,$5,$6,$7,1) ON CONFLICT DO NOTHING`,
						p.TenantID, platform.ID(), employeeID, processID, now, p.UserID, api.Config.NodeID); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"updated": true, "version": version + 1})
	})

	api.Handle("DELETE /api/v1/people/{id}", "identity:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		ctx := r.Context()
		employeeID := r.PathValue("id")
		if employeeID == p.EmployeeID {
			return httpapi.Error(http.StatusBadRequest, "SELF_DELETE", "不能删除当前登录人员")
		}
		var version int64
		if err := api.DB.QueryRow(ctx, `SELECT version FROM employee WHERE tenant_id=$1 AND id=$2`, p.TenantID, employeeID).Scan(&version); err != nil {
			if err == pgx.ErrNoRows {
				return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "人员不存在")
			}
			return err
		}
		/* 业务参与校验：扫描所有 employee_id 列（账号/档案附属表除外），有记录只允许停用。 */
		cols, err := api.DB.Query(ctx, `SELECT c.table_name,c.column_name FROM information_schema.columns c
			WHERE c.table_schema='public' AND c.column_name LIKE '%employee_id%' AND c.table_name != 'employee'
			AND EXISTS (SELECT 1 FROM information_schema.columns t WHERE t.table_schema=c.table_schema AND t.table_name=c.table_name AND t.column_name='tenant_id')
			ORDER BY c.table_name,c.column_name`)
		if err != nil {
			return err
		}
		type ref struct{ table, column string }
		refs := []ref{}
		for cols.Next() {
			var table, column string
			if err = cols.Scan(&table, &column); err != nil {
				cols.Close()
				return err
			}
			if employeeCompanionTables[table] {
				continue
			}
			refs = append(refs, ref{table, column})
		}
		cols.Close()
		for _, item := range refs {
			var used bool
			sql := fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE tenant_id=$1 AND %s=$2)`, quoteIdent(item.table), quoteIdent(item.column))
			if err = api.DB.QueryRow(ctx, sql, p.TenantID, employeeID).Scan(&used); err != nil {
				return err
			}
			if used {
				return httpapi.Error(http.StatusConflict, "EMPLOYEE_IN_USE", fmt.Sprintf("该员工已参与业务（%s），不能删除，只能停用", item.table))
			}
		}

		var accountID string
		_ = api.DB.QueryRow(ctx, `SELECT COALESCE(id,'') FROM user_account WHERE tenant_id=$1 AND employee_id=$2`, p.TenantID, employeeID).Scan(&accountID)
		err = withTx(ctx, api, p.TenantID, "employee", employeeID, func(tx *dualwrite.Tx) error {
			if accountID != "" {
				if err := execTwo(ctx, tx, `DELETE FROM user_role WHERE tenant_id=$1 AND user_id=$2`, p.TenantID, accountID); err != nil {
					return err
				}
				if err := execTwo(ctx, tx, `DELETE FROM user_account WHERE tenant_id=$1 AND id=$2`, p.TenantID, accountID); err != nil {
					return err
				}
			}
			for _, table := range []string{"employee_skill", "employee_org_binding", "sensitive_view_request"} {
				if err := execTwo(ctx, tx, fmt.Sprintf(`DELETE FROM %s WHERE tenant_id=$1 AND employee_id=$2`, quoteIdent(table)), p.TenantID, employeeID); err != nil {
					return err
				}
			}
			affected, err := dualwrite.ExecBothPairResult(ctx, tx,
				`DELETE FROM employee WHERE tenant_id=$1 AND id=$2 AND version=$3`,
				`DELETE FROM employee WHERE tenant_id=$1 AND id=$2`,
				[]any{p.TenantID, employeeID, version}, []any{p.TenantID, employeeID})
			if err != nil {
				return err
			}
			if affected == 0 {
				return httpapi.Error(http.StatusConflict, "VERSION_CONFLICT", "人员信息已变更，请刷新后重试")
			}
			return nil
		})
		if err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"deleted": true})
	})
}
