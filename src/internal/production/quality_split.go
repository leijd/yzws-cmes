package production

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/jackc/pgx/v5"
)

/* C.5.3 质量分流：一扎按质量状态拆分量（合格在流/返工中/补做中/缺件/报废），台账记流水可追溯 */

func writeQualitySplit(ctx context.Context, tx *dualwrite.Tx, p auth.Principal, nodeID, bundleID, state, direction string, qty int64, processSnapshotID, sourceType, sourceID, remark string) error {
	if qty <= 0 {
		return nil
	}
	now := platform.Now()
	return dualwrite.ExecBoth(ctx, tx, `INSERT INTO bundle_quality_split(tenant_id,id,bundle_id,quality_state,direction,qty,process_snapshot_id,source_type,source_id,remark,created_at,created_by,created_node)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		p.TenantID, platform.ID(), bundleID, state, direction, qty, optionalText(&processSnapshotID), optionalText(&sourceType), optionalText(&sourceID), optionalText(&remark), now, p.UserID, nodeID)
}

/* 报废余额：巡检报废数 - 已生成补做单 - 已转缺件（来源为同一张巡检单） */
func scrappedBalance(ctx context.Context, tx pgx.Tx, tenantID, sourceType, sourceID string, scrappedQty int64) (int64, error) {
	var remakeQty int64
	reworkCol := "process_inspection_id"
	if sourceType == "final_inspection" {
		reworkCol = "inspection_id"
	}
	if err := tx.QueryRow(ctx, "SELECT COALESCE(SUM(qty),0) FROM rework_order WHERE tenant_id=$1 AND "+reworkCol+"=$2 AND kind='remake' AND status<>'cancelled'", tenantID, sourceID).Scan(&remakeQty); err != nil {
		return 0, err
	}
	var shortageQty int64
	if err := tx.QueryRow(ctx, "SELECT COALESCE(SUM(qty),0) FROM bundle_quality_split WHERE tenant_id=$1 AND source_type=$2 AND source_id=$3 AND quality_state='shortage' AND direction='in'", tenantID, sourceType, sourceID).Scan(&shortageQty); err != nil {
		return 0, err
	}
	return scrappedQty - remakeQty - shortageQty, nil
}

func registerQualitySplit(api *httpapi.API) {
	/* 扎质量分量构成：按状态聚合 sum(in)-sum(out) */
	api.Handle("GET /api/v1/bundles/{id}/quality-split", "work_order:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		bundleID := r.PathValue("id")
		var bundleQty, shortageQty int64
		var shortageReason *string
		var shortageClosedAt *int64
		if err := api.DB.QueryRow(r.Context(), "SELECT current_qty,shortage_qty,shortage_reason,shortage_closed_at FROM bundle WHERE tenant_id=$1 AND id=$2", p.TenantID, bundleID).Scan(&bundleQty, &shortageQty, &shortageReason, &shortageClosedAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(404, "NOT_FOUND", "扎不存在")
			}
			return err
		}
		rows, err := api.DB.Query(r.Context(), `SELECT quality_state,COALESCE(SUM(CASE WHEN direction='in' THEN qty ELSE -qty END),0)::bigint
			FROM bundle_quality_split WHERE tenant_id=$1 AND bundle_id=$2 GROUP BY quality_state`, p.TenantID, bundleID)
		if err != nil {
			return err
		}
		defer rows.Close()
		split := map[string]int64{"normal": 0, "rework": 0, "remake": 0, "shortage": 0, "scrapped": 0}
		for rows.Next() {
			var state string
			var qty int64
			if err := rows.Scan(&state, &qty); err != nil {
				return err
			}
			split[state] = qty
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{
			"bundle_id": bundleID, "bundle_qty": bundleQty,
			"normal": split["normal"], "rework": split["rework"], "remake": split["remake"],
			"shortage": split["shortage"], "scrapped": split["scrapped"],
			"shortage_qty": shortageQty, "shortage_reason": shortageReason, "shortage_closed_at": shortageClosedAt,
		})
	})

	/* 线检报废转缺件：补做补不了时由主管级确认，扎继续流转 */
	api.Handle("POST /api/v1/process-inspections/{id}/shortage", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Qty    int64  `json:"qty"`
			Reason string `json:"reason"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.Qty <= 0 || strings.TrimSpace(in.Reason) == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "缺件数量和原因必填")
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var bundleID, processSnapshotID, status string
		var scrappedQty int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT bundle_id,process_snapshot_id,scrapped_qty,status FROM process_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&bundleID, &processSnapshotID, &scrappedQty, &status); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(404, "NOT_FOUND", "巡检单不存在")
			}
			return err
		}
		if status != "confirmed" {
			return httpapi.Error(409, "INVALID_STATE", "巡检确认后才能转缺件")
		}
		balance, err := scrappedBalance(r.Context(), dwQ(tx), p.TenantID, "process_inspection", r.PathValue("id"), scrappedQty)
		if err != nil {
			return err
		}
		if in.Qty > balance {
			return httpapi.Error(400, "QUANTITY_EXCEEDED", "缺件数量超过报废可转余额（可转 "+itoa(balance)+"）")
		}
		if err := convertShortage(r.Context(), tx, api, p, bundleID, processSnapshotID, "process_inspection", r.PathValue("id"), in.Qty, strings.TrimSpace(in.Reason)); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "shortage", "process_inspection", r.PathValue("id"), nil, in, in.Reason); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"id": r.PathValue("id"), "shortage_qty": in.Qty})
	})

	/* 总检报废转缺件 */
	api.Handle("POST /api/v1/final-inspections/{id}/shortage", "work_order:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Qty    int64  `json:"qty"`
			Reason string `json:"reason"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.Qty <= 0 || strings.TrimSpace(in.Reason) == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "缺件数量和原因必填")
		}
		tx, err := dwBegin(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var bundleID, status string
		var scrappedQty int64
		if err := dwQ(tx).QueryRow(r.Context(), "SELECT bundle_id,scrapped_qty,status FROM final_inspection WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, r.PathValue("id")).Scan(&bundleID, &scrappedQty, &status); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(404, "NOT_FOUND", "总检记录不存在")
			}
			return err
		}
		if status != "confirmed" {
			return httpapi.Error(409, "INVALID_STATE", "总检确认后才能转缺件")
		}
		balance, err := scrappedBalance(r.Context(), dwQ(tx), p.TenantID, "final_inspection", r.PathValue("id"), scrappedQty)
		if err != nil {
			return err
		}
		if in.Qty > balance {
			return httpapi.Error(400, "QUANTITY_EXCEEDED", "缺件数量超过报废可转余额（可转 "+itoa(balance)+"）")
		}
		if err := convertShortage(r.Context(), tx, api, p, bundleID, "", "final_inspection", r.PathValue("id"), in.Qty, strings.TrimSpace(in.Reason)); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), dwQ(tx), p, api.Config.NodeID, "shortage", "final_inspection", r.PathValue("id"), nil, in, in.Reason); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"id": r.PathValue("id"), "shortage_qty": in.Qty})
	})
}

func convertShortage(ctx context.Context, tx *dualwrite.Tx, api *httpapi.API, p auth.Principal, bundleID, processSnapshotID, sourceType, sourceID string, qty int64, reason string) error {
	now := platform.Now()
	if err := dualwrite.ExecBoth(ctx, tx, `UPDATE bundle SET shortage_qty=shortage_qty+$1,shortage_reason=$2,shortage_closed_at=$3,updated_at=$3 WHERE tenant_id=$4 AND id=$5`,
		qty, reason, now, p.TenantID, bundleID); err != nil {
		return err
	}
	if err := writeQualitySplit(ctx, tx, p, api.Config.NodeID, bundleID, "scrapped", "out", qty, processSnapshotID, sourceType, sourceID, "转缺件："+reason); err != nil {
		return err
	}
	return writeQualitySplit(ctx, tx, p, api.Config.NodeID, bundleID, "shortage", "in", qty, processSnapshotID, sourceType, sourceID, reason)
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}
