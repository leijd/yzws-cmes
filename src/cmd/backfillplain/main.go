// backfillplain 把密文库有、明文库缺的行按 (tenant_id,id) 补回明文库。
// 敏感表（tenant/employee/user_account/customer/supplier/visitor_lead）与密钥表不在此工具范围，
// 避免把 enc:v1 密文写进明文库。默认 dry-run，确认后用 -dry-run=false 执行。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"sort"
	"strings"

	"clothp/internal/config"
	"clothp/internal/datastore"

	"github.com/jackc/pgx/v5/pgxpool"
)

var tables = []string{
	"org_unit", "role", "permission", "role_permission", "mgmt_level", "feature_setting",
	"material", "material_receipt", "material_receipt_line", "material_issue", "material_issue_line", "inventory_ledger",
	"product", "process_definition", "product_process", "product_process_edge",
	"cutting_order", "cutting_sheet", "cutting_bundle_detail", "bundle_part", "ticket", "bundle_quality_split",
	"task_bundle_assignment", "task_transfer",
	"process_inspection", "iqc_result", "report_review", "rework_order",
	"payroll_sheet", "payroll_item", "piecework_entry",
	"attendance_qr_ticket", "attendance_record", "auth_login_log",
	"command_request", "notification", "audit_log",
	"sensitive_view_grant", "sensitive_view_request", "employee_skill",
	"process_progress_projection", "style_progress_projection", "workflow_badge_edge", "payment",
}

func columns(ctx context.Context, pool *pgxpool.Pool, table string) (map[string]bool, error) {
	rows, err := pool.Query(ctx, `SELECT column_name FROM information_schema.columns WHERE table_schema='public' AND table_name=$1`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out[c] = true
	}
	return out, rows.Err()
}

func plainKeys(ctx context.Context, pool *pgxpool.Pool, table string) (map[string]bool, error) {
	rows, err := pool.Query(ctx, fmt.Sprintf(`SELECT COALESCE(tenant_id::text,'')||'/'||COALESCE(id::text,'') FROM "%s"`, table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

func main() {
	dryRun := flag.Bool("dry-run", true, "只报告不写入")
	flag.Parse()
	cfg, err := config.Load("config.yaml")
	if err != nil {
		log.Fatal(err)
	}
	store, err := datastore.Open(context.Background(), cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	totalMissing, totalInserted := 0, 0
	for _, table := range tables {
		plainCols, err := columns(ctx, store.Plain, table)
		if err != nil {
			fmt.Printf("%-34s 跳过：明文库列读取失败: %v\n", table, err)
			continue
		}
		secureCols, err := columns(ctx, store.Secure, table)
		if err != nil {
			fmt.Printf("%-34s 跳过：密文库列读取失败: %v\n", table, err)
			continue
		}
		cols := []string{}
		for c := range secureCols {
			if plainCols[c] {
				cols = append(cols, c)
			}
		}
		sort.Strings(cols)
		pkeys, err := plainKeys(ctx, store.Plain, table)
		if err != nil {
			fmt.Printf("%-34s 跳过：明文库键读取失败: %v\n", table, err)
			continue
		}
		rows, err := store.Secure.Query(ctx, fmt.Sprintf(`SELECT %s FROM "%s"`, quoteList(cols), table))
		if err != nil {
			fmt.Printf("%-34s 跳过：密文库读取失败: %v\n", table, err)
			continue
		}
		colList := quoteList(cols)
		placeholders := make([]string, len(cols))
		for i := range cols {
			placeholders[i] = fmt.Sprintf("$%d", i+1)
		}
		insertSQL := fmt.Sprintf(`INSERT INTO "%s"(%s) VALUES(%s) ON CONFLICT DO NOTHING`, table, colList, strings.Join(placeholders, ","))
		missing, inserted, failed := 0, 0, 0
		var firstErr error
		for rows.Next() {
			vals, err := rows.Values()
			if err != nil {
				failed++
				continue
			}
			/* 两库 schema 漂移：密文库可空的 device_info 在明文库是 NOT NULL */
			if table == "auth_login_log" {
				for i, c := range cols {
					if c == "device_info" && vals[i] == nil {
						vals[i] = "{}"
					}
				}
			}
			tenantID, id := cell(vals[indexOf(cols, "tenant_id")]), cell(vals[indexOf(cols, "id")])
			if pkeys[tenantID+"/"+id] {
				continue
			}
			missing++
			if *dryRun {
				continue
			}
			if _, err := store.Plain.Exec(ctx, insertSQL, vals...); err != nil {
				failed++
				if firstErr == nil {
					firstErr = err
				}
			} else {
				inserted++
			}
		}
		rows.Close()
		if missing > 0 {
			fmt.Printf("%-34s 缺失=%d 补入=%d 失败=%d%s\n", table, missing, inserted, failed, errNote(firstErr))
		}
		totalMissing += missing
		totalInserted += inserted
	}
	fmt.Printf("合计缺失=%d 补入=%d dry-run=%t\n", totalMissing, totalInserted, *dryRun)
}

func cell(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func indexOf(cols []string, name string) int {
	for i, c := range cols {
		if c == name {
			return i
		}
	}
	return -1
}

func quoteList(cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = `"` + c + `"`
	}
	return strings.Join(q, ",")
}

func errNote(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 160 {
		s = s[:160]
	}
	return " 首错=" + s
}
