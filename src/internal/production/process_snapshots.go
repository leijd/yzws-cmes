package production

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/shopspring/decimal"
)

type snapshotRouteItem struct {
	id          string
	processID   string
	code        string
	name        string
	sourceOrder int
	price       string
	ratio       string
	department  string
	seconds     int64
	parallel    bool
	critical    bool
	required    bool
	defects     string
	prevIDs     []string
}

func createWorkOrderProcessSnapshotVersions(ctx context.Context, tx *dualwrite.Tx, tenantID, productID string, productVersion int64, userID, nodeID string) error {
	routes, err := collectSnapshotRoutes(ctx, tx, tenantID, productID, productVersion)
	if err != nil {
		return err
	}
	if len(routes) == 0 {
		return nil
	}
	type workOrderRow struct {
		id      string
		planned int64
		current int64
	}
	rows, err := dwQ(tx).Query(ctx, `SELECT wo.id,wo.planned_product_qty,
		COALESCE((SELECT MAX(s.snapshot_version) FROM work_order_process_snapshot s WHERE s.tenant_id=wo.tenant_id AND s.work_order_id=wo.id),0)
		FROM work_order wo WHERE wo.tenant_id=$1 AND wo.product_id=$2 AND wo.status='in_production'`, tenantID, productID)
	if err != nil {
		return err
	}
	orders := []workOrderRow{}
	for rows.Next() {
		var wo workOrderRow
		if err := rows.Scan(&wo.id, &wo.planned, &wo.current); err != nil {
			rows.Close()
			return err
		}
		orders = append(orders, wo)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, wo := range orders {
		version := wo.current + 1
		for seq, route := range routes {
			ratio, err := decimal.NewFromString(route.ratio)
			if err != nil || !ratio.IsPositive() {
				return fmt.Errorf("工序配比无效: %s", route.ratio)
			}
			qty := ratio.Mul(decimal.NewFromInt(wo.planned)).Round(0).IntPart()
			if qty <= 0 {
				return fmt.Errorf("工序计划量无效: %s", route.ratio)
			}
			prevJSON, _ := json.Marshal(route.prevIDs)
			flags := fmt.Sprintf(`{"parallel":%t,"critical":%t,"required":%t}`, route.parallel, route.critical, route.required)
			now := platform.Now()
			if err := dualwrite.ExecBoth(ctx, tx, `INSERT INTO work_order_process_snapshot(tenant_id,id,work_order_id,product_process_id,snapshot_version,sequence_no,process_code,process_name,planned_qty,unit_price,report_ratio,department_id,standard_work_seconds,route_flags,defect_config,prev_ids,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
				tenantID, platform.ID(), wo.id, route.id, version, seq+1, route.code, route.name, qty, route.price, route.ratio, route.department, route.seconds, flags, route.defects, string(prevJSON), now); err != nil {
				return err
			}
			if err := dualwrite.ExecBoth(ctx, tx, `INSERT INTO production_task(tenant_id,id,work_order_id,product_process_id,snapshot_version,department_id,planned_qty,unit_price,report_ratio,standard_work_seconds,status,created_at,created_by,created_node,updated_at,updated_by,updated_node) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'unassigned',$11,$12,$13,$11,$12,$13)`,
				tenantID, platform.ID(), wo.id, route.id, version, route.department, qty, route.price, route.ratio, route.seconds, now, userID, nodeID); err != nil {
				return err
			}
		}
		if err := dualwrite.ExecBoth(ctx, tx, `UPDATE bundle SET process_snapshot_version=$3 WHERE tenant_id=$1 AND work_order_id=$2
			AND NOT EXISTS (SELECT 1 FROM work_report wr WHERE wr.tenant_id=bundle.tenant_id AND wr.bundle_id=bundle.id)`, tenantID, wo.id, version); err != nil {
			return err
		}
	}
	return nil
}

func collectSnapshotRoutes(ctx context.Context, tx *dualwrite.Tx, tenantID, productID string, productVersion int64) ([]snapshotRouteItem, error) {
	rows, err := dwQ(tx).Query(ctx, `SELECT pp.id,pp.process_id,pd.process_code,pd.name,pp.sequence_no,
		pp.unit_price::text,pp.report_ratio::text,COALESCE(pp.department_id,''),COALESCE(pp.standard_work_seconds,0),
		COALESCE(pp.is_parallel,FALSE),COALESCE(pp.is_critical,FALSE),COALESCE(pp.is_required,TRUE),COALESCE(pp.defect_config::text,'[]')
		FROM product_process pp JOIN process_definition pd ON pd.tenant_id=pp.tenant_id AND pd.id=pp.process_id
		WHERE pp.tenant_id=$1 AND pp.product_id=$2 AND pp.product_version=$3`, tenantID, productID, productVersion)
	if err != nil {
		return nil, err
	}
	byID := map[string]*snapshotRouteItem{}
	ids := []string{}
	for rows.Next() {
		item := &snapshotRouteItem{}
		if err := rows.Scan(&item.id, &item.processID, &item.code, &item.name, &item.sourceOrder,
			&item.price, &item.ratio, &item.department, &item.seconds, &item.parallel, &item.critical, &item.required, &item.defects); err != nil {
			rows.Close()
			return nil, err
		}
		byID[item.id] = item
		ids = append(ids, item.id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	edges, err := dwQ(tx).Query(ctx, `SELECT from_id,to_id FROM product_process_edge WHERE tenant_id=$1 AND product_id=$2 AND product_version=$3`, tenantID, productID, productVersion)
	if err != nil {
		return nil, err
	}
	indeg := map[string]int{}
	adj := map[string][]string{}
	for _, id := range ids {
		indeg[id] = 0
	}
	for edges.Next() {
		var from, to string
		if err := edges.Scan(&from, &to); err != nil {
			edges.Close()
			return nil, err
		}
		if byID[from] == nil || byID[to] == nil {
			continue
		}
		adj[from] = append(adj[from], to)
		indeg[to]++
		byID[to].prevIDs = append(byID[to].prevIDs, from)
	}
	edges.Close()
	if err := edges.Err(); err != nil {
		return nil, err
	}
	queue := []string{}
	for _, id := range ids {
		if indeg[id] == 0 {
			queue = append(queue, id)
		}
	}
	sort.Slice(queue, func(i, j int) bool { return byID[queue[i]].sourceOrder < byID[queue[j]].sourceOrder })
	result := []snapshotRouteItem{}
	visited := 0
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		visited++
		result = append(result, *byID[cur])
		for _, next := range adj[cur] {
			indeg[next]--
			if indeg[next] == 0 {
				queue = append(queue, next)
				sort.Slice(queue, func(i, j int) bool { return byID[queue[i]].sourceOrder < byID[queue[j]].sourceOrder })
			}
		}
	}
	if visited != len(ids) {
		return nil, httpapi.Error(http.StatusBadRequest, "CYCLE_IN_ROUTE", "工序拓扑存在循环依赖，请检查连线")
	}
	return result, nil
}

func registerProcessSnapshots(api *httpapi.API) {
	api.Handle("POST /api/v1/bundles/{id}/use-latest-process-version", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		api := currentAPI
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var workOrderID string
		var current int64
		if err := dwQ(tx).QueryRow(r.Context(), `SELECT work_order_id,COALESCE(process_snapshot_version,1) FROM bundle WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, p.TenantID, r.PathValue("id")).Scan(&workOrderID, &current); err != nil {
			return httpapi.Error(404, "NOT_FOUND", "扎不存在")
		}
		var latest int64
		if err := dwQ(tx).QueryRow(r.Context(), `SELECT COALESCE(MAX(snapshot_version),1) FROM work_order_process_snapshot WHERE tenant_id=$1 AND work_order_id=$2`, p.TenantID, workOrderID).Scan(&latest); err != nil {
			return err
		}
		if latest <= current {
			return httpapi.JSON(w, 200, map[string]any{"process_snapshot_version": current, "changed": false})
		}
		now := platform.Now()
		if err := dualwrite.ExecBoth(r.Context(), tx, `UPDATE task_bundle_assignment SET status='revoked',revoked_by=$4,revoked_at=$5,revoked_reason='工序快照版本重置' WHERE tenant_id=$1 AND bundle_id=$2 AND status='active' AND task_id IN (SELECT id FROM production_task WHERE tenant_id=$1 AND snapshot_version=$3)`, p.TenantID, r.PathValue("id"), current, p.UserID, now); err != nil {
			return err
		}
		if err := dualwrite.ExecBoth(r.Context(), tx, `UPDATE bundle SET process_snapshot_version=$3 WHERE tenant_id=$1 AND id=$2`, p.TenantID, r.PathValue("id"), latest); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "reset_process_version", "bundle", r.PathValue("id"), map[string]any{"process_snapshot_version": current}, map[string]any{"process_snapshot_version": latest}, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"process_snapshot_version": latest, "changed": true})
	})
}
