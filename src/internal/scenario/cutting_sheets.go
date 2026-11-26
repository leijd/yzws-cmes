package scenario

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"github.com/jackc/pgx/v5"
)

/* 裁床单两级录入（设计 4.19.1 / 5.17 / 6.11）。
 * 上级：cutting_sheet 主表 + cutting_bed 床次行；下级：cutting_bundle_detail 扎号明细。
 * 草稿写入 cutting_bed_draft（每分钟自动保存）；正式保存才写业务明细并回写上级汇总。 */

type bedInput struct {
	ID           string `json:"id"`
	WorkOrderID  string `json:"work_order_id"`
	ProjectID    string `json:"project_id"`
	StyleNo      string `json:"style_no"`
	StyleName    string `json:"style_name"`
	CustomerID   string `json:"customer_id"`
	Color        string `json:"color"`
	BedNo        string `json:"bed_no"`
	MarkerNo     string `json:"marker_no"`
	FabricLayers int64  `json:"fabric_layers"`
	CutQty       int64  `json:"cut_qty"`
	BundleRange  string `json:"bundle_range"`
	SizeRatio    any    `json:"size_ratio"`
	CutterID     string `json:"cutter_id"`
	ReviewerID   string `json:"reviewer_id"`
	Remark       string `json:"remark"`
	SortNo       int    `json:"sort_no"`
}

type detailInput struct {
	ID          string   `json:"id"`
	Size        string   `json:"size"`
	BundleNo    string   `json:"bundle_no"`
	PieceQty    int64    `json:"piece_qty"`
	Parts       []string `json:"parts"`
	WorkOrderNo string   `json:"work_order_no"`
	StyleNo     string   `json:"style_no"`
	Color       string   `json:"color"`
	BedNo       string   `json:"bed_no"`
	SortNo      int      `json:"sort_no"`
}

func registerCuttingSheets(api *httpapi.API) {
	/* 1. 裁床单列表（三态：状态/场景筛选） */
	api.Handle("GET /api/v1/cutting-sheets", "cutting:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		args := []any{p.TenantID}
		where := "s.tenant_id=$1"
		if v := strings.TrimSpace(r.URL.Query().Get("scene_type")); v != "" {
			args = append(args, v)
			where += fmt.Sprintf(" AND s.scene_type=$%d", len(args))
		}
		if v := strings.TrimSpace(r.URL.Query().Get("status")); v != "" {
			args = append(args, v)
			where += fmt.Sprintf(" AND s.status=$%d", len(args))
		}
		if v := strings.TrimSpace(r.URL.Query().Get("keyword")); v != "" {
			args = append(args, "%"+v+"%")
			where += fmt.Sprintf(" AND s.cutting_no ILIKE $%d", len(args))
		}
		args = append(args, 200)
		rows, err := api.DBW.Query(r.Context(), `SELECT s.id,s.cutting_no,s.scene_type,s.scene_sub,s.cutting_date,s.status,
			COALESCE(c.name,''),COALESCE(s.remark,''),s.version,COALESCE(p.project_code,''),COALESCE(s.project_id,''),
			(SELECT COUNT(*) FROM cutting_bed b WHERE b.tenant_id=s.tenant_id AND b.sheet_id=s.id),
			COALESCE((SELECT b.style_no FROM cutting_bed b WHERE b.tenant_id=s.tenant_id AND b.sheet_id=s.id ORDER BY b.sort_no,b.id LIMIT 1),''),
			COALESCE((SELECT b.color FROM cutting_bed b WHERE b.tenant_id=s.tenant_id AND b.sheet_id=s.id ORDER BY b.sort_no,b.id LIMIT 1),''),
			COALESCE(s.total_qty,(SELECT COALESCE(SUM(d.piece_qty),0) FROM cutting_bed b JOIN cutting_bundle_detail d ON d.tenant_id=b.tenant_id AND d.bed_id=b.id WHERE b.tenant_id=s.tenant_id AND b.sheet_id=s.id))
			FROM cutting_sheet s LEFT JOIN customer c ON c.tenant_id=s.tenant_id AND c.id=s.customer_id
			LEFT JOIN project p ON p.tenant_id=s.tenant_id AND p.id=s.project_id
			WHERE `+where+fmt.Sprintf(" ORDER BY s.cutting_date DESC,s.id DESC LIMIT $%d", len(args)), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, no, st, sub, status, customer, remark, projectCode, projectID, styleNo, color string
			var cuttingDate, version, bedCount, pieceQty int64
			if err := rows.Scan(&id, &no, &st, &sub, &cuttingDate, &status, &customer, &remark, &version, &projectCode, &projectID, &bedCount, &styleNo, &color, &pieceQty); err != nil {
				return err
			}
			items = append(items, map[string]any{"id": id, "cutting_no": no, "scene_type": st, "scene_sub": sub,
				"cutting_date": cuttingDate, "status": status, "customer_name": customer, "remark": remark,
				"project_code": projectCode, "project_id": projectID, "style_no": styleNo, "color": color, "piece_qty": pieceQty,
				"version": version, "bed_count": bedCount, "outsource": isOutsourceScene(st)})
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
	})

	/* 2. 新建裁床单（可同时带床次行，草稿自动保存） */
	api.Handle("POST /api/v1/cutting-sheets", "cutting:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			CuttingNo   string     `json:"cutting_no"`
			SceneType   string     `json:"scene_type"`
			SceneSub    string     `json:"scene_sub"`
			ProjectID   string     `json:"project_id"`
			CustomerID  string     `json:"customer_id"`
			CuttingDate int64      `json:"cutting_date"`
			TotalQty    *int64     `json:"total_qty"`
			Remark      string     `json:"remark"`
			Beds        []bedInput `json:"beds"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if !validScene(in.SceneType, in.SceneSub) {
			return httpapi.Error(http.StatusBadRequest, "SCENE_INVALID", "业务场景或子类型无效")
		}
		id, now := nowID()
		if in.CuttingNo == "" {
			in.CuttingNo = "CB" + fmt.Sprintf("%d", now)
		}
		if in.CuttingDate == 0 {
			in.CuttingDate = now
		}
		tx, err := beginTx(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		if _, err = dualwrite.ExecBothResult(r.Context(), tx, `INSERT INTO cutting_sheet(tenant_id,id,cutting_no,scene_type,scene_sub,project_id,customer_id,cutting_date,status,remark,total_qty,
			created_at,created_by,created_node,updated_at,updated_by,updated_node)
			VALUES($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),$8,'draft',NULLIF($9,''),$10,$11,$12,$13,$11,$12,$13)`,
			p.TenantID, id, in.CuttingNo, in.SceneType, in.SceneSub, in.ProjectID, in.CustomerID, in.CuttingDate, in.Remark, in.TotalQty,
			now, p.UserID, api.Config.NodeID); err != nil {
			return err
		}
		for _, b := range in.Beds {
			if b.ID == "" {
				b.ID = platformNewID()
			}
			if err := insertBed(r, tx, p, api.Config.NodeID, id, b, now); err != nil {
				return err
			}
		}
		if err := httpapi.Audit(r.Context(), qtx(tx), p, api.Config.NodeID, "create_cutting_sheet", "cutting_sheet", id, nil,
			map[string]any{"cutting_no": in.CuttingNo, "scene_type": in.SceneType, "scene_sub": in.SceneSub}, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusCreated, map[string]any{"id": id, "cutting_no": in.CuttingNo, "version": 1})
	})

	/* 3. 详情：主表 + 上级床次行 + 每行草稿状态 */
	api.Handle("GET /api/v1/cutting-sheets/{id}", "cutting:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var no, st, sub, status, customer, remark, projectID string
		var cuttingDate, version int64
		var storedTotal *int64
		var detailSum int64
		if err := api.DBW.QueryRow(r.Context(), `SELECT s.cutting_no,s.scene_type,s.scene_sub,s.status,COALESCE(c.name,''),
			COALESCE(s.remark,''),s.cutting_date,s.version,COALESCE(s.project_id,''),s.total_qty,
			COALESCE((SELECT SUM(d.piece_qty) FROM cutting_bed b JOIN cutting_bundle_detail d ON d.tenant_id=b.tenant_id AND d.bed_id=b.id WHERE b.tenant_id=s.tenant_id AND b.sheet_id=s.id),0)
			FROM cutting_sheet s
			LEFT JOIN customer c ON c.tenant_id=s.tenant_id AND c.id=s.customer_id
			WHERE s.tenant_id=$1 AND s.id=$2`, p.TenantID, r.PathValue("id")).Scan(&no, &st, &sub, &status, &customer, &remark, &cuttingDate, &version, &projectID, &storedTotal, &detailSum); err != nil {
			if err == pgx.ErrNoRows {
				return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "裁床单不存在")
			}
			return err
		}
		// 总件数：手填优先；未填时用下级明细件数合计回填
		totalQty := detailSum
		if storedTotal != nil {
			totalQty = *storedTotal
		}
		rows, err := api.DBW.Query(r.Context(), `SELECT b.id,COALESCE(b.work_order_id,''),COALESCE(b.project_id,''),b.style_no,
			COALESCE(b.style_name,''),COALESCE(c.name,''),b.color,b.bed_no,COALESCE(b.marker_no,''),b.fabric_layers,b.cut_qty,
			COALESCE(b.bundle_range,''),b.size_ratio::text,COALESCE(b.cutter_id,''),COALESCE(b.reviewer_id,''),
			COALESCE(b.remark,''),b.sort_no,b.status,b.version,
			(SELECT COUNT(*) FROM cutting_bundle_detail d WHERE d.tenant_id=b.tenant_id AND d.bed_id=b.id),
			(SELECT d.saved_at FROM cutting_bed_draft d WHERE d.tenant_id=b.tenant_id AND d.bed_id=b.id)
			FROM cutting_bed b LEFT JOIN customer c ON c.tenant_id=b.tenant_id AND c.id=b.customer_id
			WHERE b.tenant_id=$1 AND b.sheet_id=$2 ORDER BY b.sort_no,b.id`, p.TenantID, r.PathValue("id"))
		if err != nil {
			return err
		}
		defer rows.Close()
		beds := []map[string]any{}
		for rows.Next() {
			var bid, woID, projectID, styleNo, styleName, customerName, color, bedNo, markerNo, bundleRange, sizeRatio, cutter, reviewer, remarkB, statusB string
			var layers, cutQty, versionB, detailCount int64
			var sortNo int
			var draftAt *int64
			if err := rows.Scan(&bid, &woID, &projectID, &styleNo, &styleName, &customerName, &color, &bedNo, &markerNo,
				&layers, &cutQty, &bundleRange, &sizeRatio, &cutter, &reviewer, &remarkB, &sortNo, &statusB, &versionB, &detailCount, &draftAt); err != nil {
				return err
			}
			beds = append(beds, map[string]any{"id": bid, "work_order_id": woID, "project_id": projectID,
				"style_no": styleNo, "style_name": styleName, "customer_name": customerName, "color": color,
				"bed_no": bedNo, "marker_no": markerNo, "fabric_layers": layers, "cut_qty": cutQty,
				"bundle_range": bundleRange, "size_ratio": parseSizeRatio(sizeRatio), "cutter_id": cutter,
				"reviewer_id": reviewer, "remark": remarkB, "sort_no": sortNo, "status": statusB,
				"version": versionB, "detail_count": detailCount, "draft_at": draftAt})
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{
			"id": r.PathValue("id"), "cutting_no": no, "scene_type": st, "scene_sub": sub, "status": status,
			"project_id": projectID, "customer_name": customer, "remark": remark, "cutting_date": cuttingDate, "version": version,
			"total_qty": totalQty, "total_qty_set": storedTotal != nil, "detail_sum": detailSum,
			"outsource": isOutsourceScene(st), "beds": beds,
		})
	})

	/* 4. 上级表格批量保存：整表 beds（支持增删插、排序、复制粘贴），乐观锁 */
	api.Handle("PATCH /api/v1/cutting-sheets/{id}", "cutting:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			Version    int64      `json:"version"`
			SceneType  string     `json:"scene_type"`
			SceneSub   string     `json:"scene_sub"`
			CustomerID string     `json:"customer_id"`
			Remark     string     `json:"remark"`
			Beds       []bedInput `json:"beds"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		sheetID := r.PathValue("id")
		ctx := r.Context()
		tx, err := beginTx(ctx, api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		var version int64
		if err := qtx(tx).QueryRow(ctx, `SELECT version FROM cutting_sheet WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, p.TenantID, sheetID).Scan(&version); err != nil {
			if err == pgx.ErrNoRows {
				return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "裁床单不存在")
			}
			return err
		}
		if version != in.Version {
			return httpapi.Error(http.StatusConflict, "VERSION_CONFLICT", "裁床单已被其他操作更新，请刷新后重试")
		}
		if in.SceneType != "" && !validScene(in.SceneType, in.SceneSub) {
			return httpapi.Error(http.StatusBadRequest, "SCENE_INVALID", "业务场景或子类型无效")
		}
		now := platformNow()
		if _, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_sheet SET
			scene_type=COALESCE(NULLIF($3,''),scene_type),scene_sub=COALESCE(NULLIF($4,''),scene_sub),
			customer_id=COALESCE(NULLIF($5,''),customer_id),remark=NULLIF($6,''),
			updated_at=$7,updated_by=$8,updated_node=$9,version=version+1
			WHERE tenant_id=$1 AND id=$2`, p.TenantID, sheetID, in.SceneType, in.SceneSub, in.CustomerID, in.Remark,
			now, p.UserID, api.Config.NodeID); err != nil {
			return err
		}
		/* 未在提交列表中的床次行删除；已产生正式明细的禁止删除 */
		keep := []string{}
		for idx, b := range in.Beds {
			if b.SortNo == 0 {
				b.SortNo = idx + 1
			}
			if b.StyleNo == "" || b.Color == "" || b.BedNo == "" {
				return httpapi.Error(http.StatusBadRequest, "CUTTING_BED_REQUIRED", "款号、颜色、床次为必填")
			}
			if b.ID == "" {
				b.ID = platformNewID()
				if err := insertBed(r, tx, p, api.Config.NodeID, sheetID, b, now); err != nil {
					return err
				}
			} else {
				if _, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_bed SET work_order_id=NULLIF($3,''),project_id=NULLIF($4,''),
					style_no=$5,style_name=NULLIF($6,''),customer_id=NULLIF($7,''),color=$8,bed_no=$9,
					marker_no=NULLIF($10,''),fabric_layers=$11,cut_qty=$12,bundle_range=NULLIF($13,''),
					size_ratio=$14::jsonb,cutter_id=NULLIF($15,''),reviewer_id=NULLIF($16,''),remark=NULLIF($17,''),
					sort_no=$18,status=CASE WHEN status='locked' THEN 'locked' ELSE 'saved' END,
					updated_at=$19,updated_by=$20,updated_node=$21,version=version+1
					WHERE tenant_id=$1 AND id=$2 AND sheet_id=$22`,
					p.TenantID, b.ID, b.WorkOrderID, b.ProjectID, b.StyleNo, b.StyleName, b.CustomerID, b.Color, b.BedNo,
					b.MarkerNo, b.FabricLayers, b.CutQty, b.BundleRange, jsonString(b.SizeRatio), b.CutterID, b.ReviewerID,
					b.Remark, b.SortNo, now, p.UserID, api.Config.NodeID, sheetID); err != nil {
					return err
				}
			}
			keep = append(keep, b.ID)
		}
		rows, err := qtx(tx).Query(ctx, `SELECT id FROM cutting_bed WHERE tenant_id=$1 AND sheet_id=$2`, p.TenantID, sheetID)
		if err != nil {
			return err
		}
		existing := []string{}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				rows.Close()
				return err
			}
			existing = append(existing, v)
		}
		rows.Close()
		keepSet := map[string]bool{}
		for _, k := range keep {
			keepSet[k] = true
		}
		for _, old := range existing {
			if keepSet[old] {
				continue
			}
			var cnt int64
			if err := qtx(tx).QueryRow(ctx, `SELECT COUNT(*) FROM cutting_bundle_detail WHERE tenant_id=$1 AND bed_id=$2`, p.TenantID, old).Scan(&cnt); err != nil {
				return err
			}
			if cnt > 0 {
				return httpapi.Error(http.StatusConflict, "CUTTING_BUNDLE_LOCKED", "该床次已产生扎号明细，不能删除")
			}
			if _, err := dualwrite.ExecBothResult(ctx, tx, `DELETE FROM cutting_bed_draft WHERE tenant_id=$1 AND bed_id=$2`, p.TenantID, old); err != nil {
				return err
			}
			if _, err := dualwrite.ExecBothResult(ctx, tx, `DELETE FROM cutting_bed WHERE tenant_id=$1 AND id=$2`, p.TenantID, old); err != nil {
				return err
			}
		}
		if _, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_sheet SET status=CASE WHEN status='published' THEN status ELSE 'saved' END
			WHERE tenant_id=$1 AND id=$2`, p.TenantID, sheetID); err != nil {
			return err
		}
		if err := httpapi.Audit(ctx, qtx(tx), p, api.Config.NodeID, "save_cutting_sheet", "cutting_sheet", sheetID, nil,
			map[string]any{"bed_count": len(in.Beds)}, ""); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"saved": true, "version": in.Version + 1})
	})

	/* 4b. 删除裁床单：未发布且未分配工单才可删除；级联清理床次行/明细/草稿 */
	api.Handle("DELETE /api/v1/cutting-sheets/{id}", "cutting:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		sheetID := r.PathValue("id")
		tx, err := beginTx(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var status string
		if err := qtx(tx).QueryRow(r.Context(), "SELECT status FROM cutting_sheet WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, sheetID).Scan(&status); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "裁床单不存在")
			}
			return err
		}
		if status == "published" {
			return httpapi.Error(http.StatusConflict, "INVALID_STATE", "已发布的裁床单不能删除")
		}
		var blocked int
		if err := qtx(tx).QueryRow(r.Context(), `SELECT COUNT(*) FROM cutting_bed WHERE tenant_id=$1 AND sheet_id=$2 AND status IN ('published','locked')`, p.TenantID, sheetID).Scan(&blocked); err != nil {
			return err
		}
		if blocked > 0 {
			return httpapi.Error(http.StatusConflict, "CUTTING_BUNDLE_LOCKED", "存在已发布或已锁定的床次，不能删除")
		}
		if err := qtx(tx).QueryRow(r.Context(), "SELECT COUNT(*) FROM work_order_cutting_sheet WHERE tenant_id=$1 AND cutting_sheet_id=$2", p.TenantID, sheetID).Scan(&blocked); err != nil {
			return err
		}
		if blocked > 0 {
			return httpapi.Error(http.StatusConflict, "CUTTING_BUNDLE_LOCKED", "裁床单已分配到生产工单，不能删除")
		}
		/* 流程待办下一步业务数据检查：本单扎号明细产生的菲票/扎号，只要已有下游
		 * 业务记录（报工/工序巡检/总检/成品入库/返工），即说明已流转到下一步节点，禁止删除 */
		downstreamTables := []string{"work_report", "process_inspection", "final_inspection", "finished_receipt", "rework_order"}
		for _, table := range downstreamTables {
			var used int
			if err := qtx(tx).QueryRow(r.Context(), fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE tenant_id=$1 AND bundle_id IN (
				SELECT tk.bundle_id FROM ticket tk
				JOIN cutting_bundle_detail d ON d.tenant_id=tk.tenant_id AND d.ticket_id=tk.id
				JOIN cutting_bed b ON b.tenant_id=d.tenant_id AND d.bed_id=b.id
				WHERE b.tenant_id=$1 AND b.sheet_id=$2)`, table), p.TenantID, sheetID).Scan(&used); err != nil {
				return err
			}
			if used > 0 {
				return httpapi.Error(http.StatusConflict, "CUTTING_DOWNSTREAM_DATA", "流程下游已存在相关业务数据（报工/质检/入库等），不能删除")
			}
		}
		if _, err := dualwrite.ExecBothResult(r.Context(), tx, `DELETE FROM cutting_bed_draft WHERE tenant_id=$1 AND bed_id IN (SELECT id FROM cutting_bed WHERE tenant_id=$1 AND sheet_id=$2)`, p.TenantID, sheetID); err != nil {
			return err
		}
		if _, err := dualwrite.ExecBothResult(r.Context(), tx, `DELETE FROM cutting_bundle_detail WHERE tenant_id=$1 AND bed_id IN (SELECT id FROM cutting_bed WHERE tenant_id=$1 AND sheet_id=$2)`, p.TenantID, sheetID); err != nil {
			return err
		}
		if _, err := dualwrite.ExecBothResult(r.Context(), tx, "DELETE FROM cutting_bed WHERE tenant_id=$1 AND sheet_id=$2", p.TenantID, sheetID); err != nil {
			return err
		}
		if _, err := dualwrite.ExecBothResult(r.Context(), tx, "DELETE FROM cutting_sheet WHERE tenant_id=$1 AND id=$2", p.TenantID, sheetID); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), qtx(tx), p, api.Config.NodeID, "delete_cutting_sheet", "cutting_sheet", sheetID, map[string]any{"status": status}, nil, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"deleted": true, "id": sheetID})
	})

	/* 5. 按上级行生成下级扎号明细草稿（可重复生成、覆盖草稿） */
	api.Handle("POST /api/v1/cutting-sheets/{id}/details/generate", "cutting:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			BedID string `json:"bed_id"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		bed, err := loadBed(r, api, p, r.PathValue("id"), in.BedID)
		if err != nil {
			return err
		}
		rows := generateDetails(bed)
		if err := saveDraft(r, api, p, bed, rows); err != nil {
			return err
		}
		if err := auditWrite(r.Context(), api, p, "generate_cutting_details", "cutting_bed", bed.ID,
			map[string]any{"row_count": len(rows), "draft": true}); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"rows": rows, "count": len(rows), "draft": true})
	})

	/* 6. 下级明细查询：只读正式记录（不再自动保存草稿，避免草稿覆盖正式明细显示） */
	api.Handle("GET /api/v1/cutting-sheets/{id}/details", "cutting:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		bedID := r.URL.Query().Get("bed_id")
		bed, err := loadBed(r, api, p, r.PathValue("id"), bedID)
		if err != nil {
			return err
		}
		rows, err := api.DBW.Query(r.Context(), `SELECT d.id,COALESCE(d.work_order_no,''),COALESCE(d.style_no,''),d.color,d.bed_no,d.size,d.bundle_no,
			d.piece_qty,d.parts::text,d.sort_no,d.locked,COALESCE(d.ticket_id,''),
			COALESCE(tk.public_code,''),COALESCE(tk.bundle_id,''),
			COALESCE((SELECT jsonb_agg(jsonb_build_object('id',bp.id,'part_code',bp.part_code,'part_name',bp.part_name,
				'ticket_id',t2.id,'public_code',t2.public_code,'qty',bp.qty) ORDER BY bp.sort_no)
				FROM bundle_part bp JOIN ticket t2 ON t2.tenant_id=bp.tenant_id AND t2.bundle_part_id=bp.id
				WHERE bp.tenant_id=d.tenant_id AND bp.bundle_id=tk.bundle_id),'[]'::jsonb)::text
			FROM cutting_bundle_detail d
			LEFT JOIN ticket tk ON tk.tenant_id=d.tenant_id AND tk.id=d.ticket_id
			WHERE d.tenant_id=$1 AND d.bed_id=$2 ORDER BY d.sort_no,d.id`, p.TenantID, bedID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, wo, style, color, bedNo, size, bundleNo, parts, ticketID, ticketCode, bundleID, ticketPartsRaw string
			var qty int64
			var sortNo int
			var locked bool
			if err := rows.Scan(&id, &wo, &style, &color, &bedNo, &size, &bundleNo, &qty, &parts, &sortNo, &locked, &ticketID, &ticketCode, &bundleID, &ticketPartsRaw); err != nil {
				return err
			}
			var ticketParts []map[string]any
			if err := json.Unmarshal([]byte(ticketPartsRaw), &ticketParts); err != nil {
				ticketParts = []map[string]any{}
			}
			items = append(items, map[string]any{"id": id, "work_order_no": wo, "style_no": style, "color": color, "bed_no": bedNo,
				"size": size, "bundle_no": bundleNo, "piece_qty": qty, "parts": parseParts(parts),
				"sort_no": sortNo, "locked": locked, "ticket_id": ticketID, "ticket_public_code": ticketCode,
				"bundle_id": bundleID, "ticket_parts": ticketParts})
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"rows": items, "draft": false, "bed": bed})
	})

	/* 7. 每分钟自动保存草稿：只更新草稿区与上级草稿汇总字段，不写正式业务记录 */
	api.Handle("PUT /api/v1/cutting-sheets/{id}/details/autosave", "cutting:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			BedID string        `json:"bed_id"`
			Rows  []detailInput `json:"rows"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		bed, err := loadBed(r, api, p, r.PathValue("id"), in.BedID)
		if err != nil {
			return err
		}
		if err := saveDraft(r, api, p, bed, in.Rows); err != nil {
			return err
		}
		/* 设计 5.17：两类保存均写审计；自动保存仅记行数与时间，不记业务明细 */
		if err := auditWrite(r.Context(), api, p, "autosave_cutting_details", "cutting_bed", bed.ID,
			map[string]any{"row_count": len(in.Rows), "draft": true}); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"saved": true, "draft": true, "saved_at": platformNow(),
			"bundle_range": summarizeBundleRange(in.Rows), "size_ratio": summarizeSizeRatio(in.Rows)})
	})

	/* 8. 正式保存：扎号唯一 + 锁定校验 + 件数汇总校验 + 回写上级，同一事务 */
	api.Handle("PUT /api/v1/cutting-sheets/{id}/details", "cutting:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			BedID string        `json:"bed_id"`
			Rows  []detailInput `json:"rows"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		bed, err := loadBed(r, api, p, r.PathValue("id"), in.BedID)
		if err != nil {
			return err
		}
		ctx := r.Context()
		tx, err := beginTx(ctx, api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		/* 扎号唯一（床次内） */
		seen := map[string]bool{}
		var total int64
		for _, d := range in.Rows {
			d.BundleNo = strings.TrimSpace(d.BundleNo)
			if d.BundleNo == "" || d.Size == "" || d.PieceQty <= 0 {
				return httpapi.Error(http.StatusBadRequest, "CUTTING_DETAIL_REQUIRED", "码数、扎号、件数为必填且件数须大于 0")
			}
			if seen[d.BundleNo] {
				return httpapi.Error(http.StatusConflict, "CUTTING_BUNDLE_DUPLICATE", "同一床次内扎号重复："+d.BundleNo)
			}
			seen[d.BundleNo] = true
			total += d.PieceQty
		}
		/* 本床裁片数(cut_qty)与下级明细件数(piece_qty)彼此独立：
		 * 保存扎号明细不再改动/校验裁片数，裁片数由床次行单独维护。
		 * 仅发布到工单时要求裁片数>0（既有 cutting_order CHECK 约束）。 */
		/* 已锁定行不允许删除或改数：先删掉本次未提交的未锁定行，保留已提交行再逐行 UPDATE */
		submittedIDs := []string{}
		submittedSet := map[string]bool{}
		for _, d := range in.Rows {
			if d.ID != "" && !submittedSet[d.ID] {
				submittedSet[d.ID] = true
				submittedIDs = append(submittedIDs, d.ID)
			}
		}
		if _, err := dualwrite.ExecBothResult(ctx, tx, `DELETE FROM cutting_bundle_detail WHERE tenant_id=$1 AND bed_id=$2 AND locked=FALSE AND NOT (id = ANY($3::text[]))`, p.TenantID, in.BedID, submittedIDs); err != nil {
			return err
		}
		var lockedCount int64
		if err := qtx(tx).QueryRow(ctx, `SELECT COUNT(*) FROM cutting_bundle_detail WHERE tenant_id=$1 AND bed_id=$2`, p.TenantID, in.BedID).Scan(&lockedCount); err != nil {
			return err
		}
		if lockedCount > 0 && len(submittedIDs) == 0 {
			return httpapi.Error(http.StatusConflict, "CUTTING_BUNDLE_LOCKED", "存在已锁定的扎号，请保留原记录后再保存")
		}
		now := platformNow()
		type existingRow struct {
			data  detailInput
			index int
		}
		existing := []existingRow{}
		toInsert := []existingRow{}
		insertDetail := func(d detailInput, idx int, id string) error {
			sortNo := d.SortNo
			if sortNo == 0 {
				sortNo = idx + 1
			}
			parts := d.Parts
			if parts == nil {
				parts = []string{}
			}
			_, err := dualwrite.ExecBothResult(ctx, tx, `INSERT INTO cutting_bundle_detail(tenant_id,id,bed_id,work_order_no,style_no,color,bed_no,
				size,bundle_no,piece_qty,parts,sort_no,locked,created_at,created_by,created_node,updated_at,updated_by,updated_node)
				VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,$10,$11::jsonb,$12,FALSE,$13,$14,$15,$13,$14,$15)`,
				p.TenantID, id, in.BedID, d.WorkOrderNo, d.StyleNo, bed.Color, bed.BedNo, d.Size, d.BundleNo,
				d.PieceQty, jsonString(parts), sortNo, now, p.UserID, api.Config.NodeID)
			return err
		}
		/* 先把已提交行的扎号临时化，避免交换扎号时撞唯一约束 */
		for idx, d := range in.Rows {
			if d.ID == "" {
				toInsert = append(toInsert, existingRow{data: d, index: idx})
				continue
			}
			tag, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_bundle_detail SET bundle_no=$4 WHERE tenant_id=$1 AND bed_id=$2 AND id=$3 AND locked=FALSE`,
				p.TenantID, in.BedID, d.ID, "__updating__"+d.ID)
			if err != nil {
				return err
			}
			if tag > 0 {
				existing = append(existing, existingRow{data: d, index: idx})
				continue
			}
			var locked bool
			err = qtx(tx).QueryRow(ctx, `SELECT locked FROM cutting_bundle_detail WHERE tenant_id=$1 AND bed_id=$2 AND id=$3`, p.TenantID, in.BedID, d.ID).Scan(&locked)
			if err == nil {
				if locked {
					continue
				}
				toInsert = append(toInsert, existingRow{data: d, index: idx})
			} else if errors.Is(err, pgx.ErrNoRows) {
				toInsert = append(toInsert, existingRow{data: d, index: idx})
			} else {
				return err
			}
		}
		for _, item := range existing {
			d := item.data
			sortNo := d.SortNo
			if sortNo == 0 {
				sortNo = item.index + 1
			}
			parts := d.Parts
			if parts == nil {
				parts = []string{}
			}
			if _, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_bundle_detail SET work_order_no=NULLIF($4,''),style_no=NULLIF($5,''),color=$6,bed_no=$7,
				size=$8,bundle_no=$9,piece_qty=$10,parts=$11::jsonb,sort_no=$12,updated_at=$13,updated_by=$14,updated_node=$15,version=version+1
				WHERE tenant_id=$1 AND bed_id=$2 AND id=$3 AND locked=FALSE`,
				p.TenantID, in.BedID, d.ID, d.WorkOrderNo, d.StyleNo, bed.Color, bed.BedNo, d.Size, d.BundleNo,
				d.PieceQty, jsonString(parts), sortNo, now, p.UserID, api.Config.NodeID); err != nil {
				return err
			}
		}
		for _, item := range toInsert {
			if err := insertDetail(item.data, item.index, platformNewID()); err != nil {
				return err
			}
		}
		bundleRange := summarizeBundleRange(in.Rows)
		sizeRatio := summarizeSizeRatio(in.Rows)
		if _, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_bed SET bundle_range=$3,size_ratio=$4::jsonb,status='saved',
			updated_at=$5,updated_by=$6,updated_node=$7,version=version+1 WHERE tenant_id=$1 AND id=$2`,
			p.TenantID, in.BedID, bundleRange, jsonString(sizeRatio), now, p.UserID, api.Config.NodeID); err != nil {
			return err
		}
		if _, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_sheet SET status=CASE WHEN status='published' THEN status ELSE 'saved' END,
			updated_at=$3,updated_by=$4,updated_node=$5 WHERE tenant_id=$1 AND id=$2`,
			p.TenantID, r.PathValue("id"), now, p.UserID, api.Config.NodeID); err != nil {
			return err
		}
		if _, err := dualwrite.ExecBothResult(ctx, tx, `DELETE FROM cutting_bed_draft WHERE tenant_id=$1 AND bed_id=$2`, p.TenantID, in.BedID); err != nil {
			return err
		}
		if err := httpapi.Audit(ctx, qtx(tx), p, api.Config.NodeID, "save_cutting_details", "cutting_bed", in.BedID, nil,
			map[string]any{"rows": len(in.Rows), "total_qty": total, "bundle_range": bundleRange}, ""); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		/* 正式保存明细即发布：不再依赖单独的发布按钮；重复发布由 bundle_id IS NULL 条件保证幂等。 */
		var bundleCount, ticketCount int64
		if err := publishCuttingBed(ctx, api, p, r.PathValue("id"), in.BedID, &bundleCount, &ticketCount); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"saved": true, "draft": false, "published": true, "count": len(in.Rows),
			"bundles": bundleCount, "tickets": ticketCount, "bundle_range": bundleRange, "size_ratio": sizeRatio, "total_qty": total})
	})

	/* 9. 批量打印菲票：按扎号明细 ID 列表，生成打印任务（print_job） */
	api.Handle("POST /api/v1/tickets/print", "cutting:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		/* 设计 5.17 为 cutting:read + 打印权限（AND），Handle 逗号是 OR，故显式校验。
		 * 打印权限取 print:read 或 print:write 任一，避免裁床负责人（模板仅有 cutting:read）被误挡。 */
		if err := requireAll(p, "cutting:read"); err != nil {
			return err
		}
		if !p.Permissions["print:read"] && !p.Permissions["print:write"] {
			return httpapi.Error(http.StatusForbidden, "FORBIDDEN", "缺少必要权限：print:read")
		}
		var in struct {
			IDs     []string `json:"ids"`
			BedID   string   `json:"bed_id"`
			Copies  int      `json:"copies"`
			Collate bool     `json:"collate"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.Copies <= 0 {
			in.Copies = 1
		}
		if in.Copies > 50 {
			in.Copies = 50
		}
		if len(in.IDs) == 0 && in.BedID == "" {
			return httpapi.Error(http.StatusBadRequest, "PRINT_TARGET_REQUIRED", "请指定要打印的扎号或整床")
		}
		if len(in.IDs) > 200 {
			return httpapi.Error(http.StatusBadRequest, "PRINT_LIMIT_EXCEEDED", "单次打印最多 200 条扎号")
		}
		args := []any{p.TenantID}
		where := "d.tenant_id=$1"
		if len(in.IDs) > 0 {
			args = append(args, in.IDs)
			where += " AND d.id=ANY($" + itoa(len(args)) + "::text[])"
		} else {
			args = append(args, in.BedID)
			where += " AND d.bed_id=$" + itoa(len(args))
		}
		rows, err := api.DBW.Query(r.Context(), `SELECT d.id,s.cutting_no,b.style_no,b.color,b.bed_no,d.size,d.bundle_no,
			d.piece_qty,d.parts::text,COALESCE(d.work_order_no,''),
			COALESCE((SELECT jsonb_object_agg(t.part_name,t.public_code) FROM ticket t
				WHERE t.tenant_id=d.tenant_id AND t.bundle_id=d.bundle_id),'{}'::jsonb)::text,
			COALESCE(tn.code,'')
			FROM cutting_bundle_detail d
			JOIN cutting_bed b ON b.tenant_id=d.tenant_id AND b.id=d.bed_id
			JOIN cutting_sheet s ON s.tenant_id=b.tenant_id AND s.id=b.sheet_id
			JOIN tenant tn ON tn.id=d.tenant_id
			WHERE `+where+` ORDER BY d.sort_no,d.id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, cuttingNo, styleNo, color, bedNo, size, bundleNo, partsRaw, woNo, ticketCodesRaw, tenantCode string
			var qty int64
			if err := rows.Scan(&id, &cuttingNo, &styleNo, &color, &bedNo, &size, &bundleNo, &qty, &partsRaw, &woNo, &ticketCodesRaw, &tenantCode); err != nil {
				return err
			}
			ticketCodes := map[string]string{}
			_ = json.Unmarshal([]byte(ticketCodesRaw), &ticketCodes)
			parts := parseParts(partsRaw)
			if len(parts) == 0 {
				parts = []string{""}
			}
			/* 每个部位单独一张菲票；未填部位时保留一张整件票 */
			for _, partName := range parts {
				legacy := fmt.Sprintf("%s|%s|%s|%s|%s", cuttingNo, bedNo, bundleNo, size, color)
				if partName != "" {
					legacy += "|" + partName
				}
				publicCode := ticketCodes[partName]
				if publicCode == "" {
					for _, code := range ticketCodes {
						publicCode = code
						break
					}
				}
				qrcode := buildCuttingScanPayload(r, api.Config.PublicBaseURL, tenantCode, publicCode)
				if qrcode == "" {
					qrcode = legacy
				}
				items = append(items, map[string]any{"id": id, "cutting_no": cuttingNo, "style_no": styleNo,
					"color": color, "bed_no": bedNo, "size": size, "bundle_no": bundleNo, "piece_qty": qty,
					"part_name": partName, "parts": []string{partName}, "work_order_no": woNo, "qrcode": qrcode})
			}
		}
		if len(items) > 1000 {
			return httpapi.Error(http.StatusBadRequest, "PRINT_LIMIT_EXCEEDED", "单次打印最多 1000 张菲票")
		}
		/* 打印任务（print_job）：无打印机/模板时只返回渲染载荷，前端走浏览器打印 */
		var printerID, templateID string
		_ = api.DBW.QueryRow(r.Context(), `SELECT id FROM printer WHERE tenant_id=$1 AND status='active' ORDER BY id LIMIT 1`, p.TenantID).Scan(&printerID)
		_ = api.DBW.QueryRow(r.Context(), `SELECT id FROM print_template WHERE tenant_id=$1 AND template_type='ticket' AND status='active' ORDER BY id LIMIT 1`, p.TenantID).Scan(&templateID)
		jobID := ""
		if printerID != "" && templateID != "" {
			jobID = platformNewID()
			_, _ = api.DBW.Exec(r.Context(), `INSERT INTO print_job(tenant_id,id,printer_id,template_id,owner_type,owner_id,
				rendered_payload,copies,status,requested_by,requested_at) VALUES($1,$2,$3,$4,'cutting_bundle_detail',$5,$6,$7,'queued',$8,$9)`,
				p.TenantID, jobID, printerID, templateID, in.BedID, jsonString(items), in.Copies, p.UserID, platformNow())
		}
		if err := auditWrite(r.Context(), api, p, "print_cutting_tickets", "cutting_bundle_detail", in.BedID,
			map[string]any{"ticket_count": len(items), "copies": in.Copies, "collate": in.Collate, "job_id": jobID}); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items), "job_id": jobID,
			"mode": map[bool]string{true: "print_job", false: "browser"}[printerID != "" && templateID != ""]})
	})

	/* 10. 发布到工单：同步生成既有 bundle 与 ticket，串接扫码报工链路 */
	api.Handle("POST /api/v1/cutting-sheets/{id}/publish", "cutting:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			BedID string `json:"bed_id"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		var bundleCount, ticketCount int64
		if err := publishCuttingBed(r.Context(), api, p, r.PathValue("id"), in.BedID, &bundleCount, &ticketCount); err != nil {
			return err
		}
		return httpapi.JSON(w, http.StatusOK, map[string]any{"published": true, "bundles": bundleCount, "tickets": ticketCount})
	})
}

/* publishCuttingBed 供显式发布与“正式保存明细即发布”共用，保持原有事务与幂等口径。 */
func publishCuttingBed(ctx context.Context, api *httpapi.API, p auth.Principal, sheetID, bedID string, bundleCount, ticketCount *int64) error {
	bed, err := loadBedCtx(ctx, api, p, sheetID, bedID)
	if err != nil {
		return err
	}
	/* 既有 cutting_order.cut_qty 有 CHECK(>0)：发布前显式校验，避免数据库 500 */
	if bed.CutQty <= 0 {
		return httpapi.Error(http.StatusBadRequest, "CUTTING_CUT_QTY_REQUIRED",
			"本床裁片数须大于 0，请在床次行填写裁片数后再发布")
	}
	if bed.WorkOrderID == "" {
		/* 裁床单先于生产工单存在：发布时直接生成未归属工单的扎号，关联时再回填工单号。 */
		tx, err := beginTx(ctx, api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		bc, tc, err := GenerateBundlesForWorkOrder(ctx, tx, p, api.Config.NodeID, "", []string{bedID})
		if err != nil {
			return err
		}
		*bundleCount, *ticketCount = bc, tc
		var linkedWorkOrder string
		err = qtx(tx).QueryRow(ctx, `SELECT w.work_order_id FROM work_order_cutting_sheet w WHERE w.tenant_id=$1 AND w.cutting_sheet_id=$2 ORDER BY w.created_at LIMIT 1`, p.TenantID, sheetID).Scan(&linkedWorkOrder)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			log.Printf("publish cutting sheet: lookup linked work order failed: %v", err)
			return err
		}
		if err == nil {
			log.Printf("publish cutting sheet: linked work order=%s, generated bundles=%d, tickets=%d", linkedWorkOrder, bc, tc)
			rows, qerr := qtx(tx).Query(ctx, `UPDATE bundle b SET work_order_id=$3
				WHERE b.tenant_id=$1 AND b.work_order_id IS NULL
				  AND b.bed_no=(SELECT bed_no FROM cutting_bed WHERE tenant_id=$1 AND id=$2)
				RETURNING b.id`, p.TenantID, bedID, linkedWorkOrder)
			if qerr != nil {
				log.Printf("publish cutting sheet: assign bundles failed: %v", qerr)
				return qerr
			}
			assigned := []string{}
			for rows.Next() {
				var bundleID string
				if err = rows.Scan(&bundleID); err != nil {
					rows.Close()
					return err
				}
				assigned = append(assigned, bundleID)
			}
			rows.Close()
			if err = RegenerateTicketCodesForWorkOrder(ctx, tx, p, linkedWorkOrder, assigned); err != nil {
				log.Printf("publish cutting sheet: regenerate ticket codes failed: %v", err)
				return err
			}
		}
		now := platformNow()
		if _, err = dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_bed SET status='published',updated_at=$3,updated_by=$4,updated_node=$5 WHERE tenant_id=$1 AND id=$2`, p.TenantID, bedID, now, p.UserID, api.Config.NodeID); err != nil {
			return err
		}
		if _, err = dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_sheet SET status='published',updated_at=$3,updated_by=$4,updated_node=$5 WHERE tenant_id=$1 AND id=$2`, p.TenantID, sheetID, now, p.UserID, api.Config.NodeID); err != nil {
			return err
		}
		if err = httpapi.Audit(ctx, qtx(tx), p, api.Config.NodeID, "publish_cutting_sheet", "cutting_sheet", sheetID, nil, map[string]any{"bed_id": bedID, "published": bc, "tickets": tc}, ""); err != nil {
			return err
		}
		if err = tx.Commit(ctx); err != nil {
			return err
		}
		return nil
	}
	tx, err := beginTx(ctx, api, p.TenantID)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var woStatus string
	if err := qtx(tx).QueryRow(ctx, `SELECT status FROM work_order WHERE tenant_id=$1 AND id=$2`, p.TenantID, bed.WorkOrderID).Scan(&woStatus); err != nil {
		if err == pgx.ErrNoRows {
			return httpapi.Error(http.StatusNotFound, "NOT_FOUND", "关联工单不存在")
		}
		return err
	}
	rows, err := qtx(tx).Query(ctx, `SELECT id,size,bundle_no,piece_qty,color,bed_no,parts::text FROM cutting_bundle_detail
		WHERE tenant_id=$1 AND bed_id=$2 AND bundle_id IS NULL ORDER BY sort_no,id`, p.TenantID, bedID)
	if err != nil {
		return err
	}
	type drow struct {
		id, size, bundleNo, color, bedNo string
		qty                              int64
		parts                            []string
	}
	list := []drow{}
	for rows.Next() {
		var d drow
		var partsRaw string
		if err := rows.Scan(&d.id, &d.size, &d.bundleNo, &d.qty, &d.color, &d.bedNo, &partsRaw); err != nil {
			rows.Close()
			return err
		}
		d.parts = parseParts(partsRaw)
		list = append(list, d)
	}
	rows.Close()
	now := platformNow()
	tc := int64(0)
	for _, d := range list {
		/* 复用既有 cutting_order（一工单一张），没有则补建 */
		var cuttingOrderID string
		err := qtx(tx).QueryRow(ctx, `SELECT id FROM cutting_order WHERE tenant_id=$1 AND work_order_id=$2`, p.TenantID, bed.WorkOrderID).Scan(&cuttingOrderID)
		if err == pgx.ErrNoRows {
			cuttingOrderID = platformNewID()
			if _, err := dualwrite.ExecBothResult(ctx, tx, `INSERT INTO cutting_order(tenant_id,id,cutting_no,work_order_id,cutting_date,bed_no,marker_no,
				fabric_layers,cut_qty,bundle_range,size_ratio,status,created_at,created_by,created_node,updated_at,updated_by,updated_node)
				VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9,NULLIF($10,''),$11::jsonb,'draft',$12,$13,$14,$12,$13,$14)`,
				p.TenantID, cuttingOrderID, "CB-"+bed.BedNo+"-"+bed.WorkOrderID, bed.WorkOrderID, now, bed.BedNo, bed.MarkerNo,
				bed.FabricLayers, bed.CutQty, bed.BundleRange, jsonString(bed.SizeRatio), now, p.UserID, api.Config.NodeID); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		detailID := platformNewID()
		if _, err := dualwrite.ExecBothResult(ctx, tx, `INSERT INTO cutting_detail(tenant_id,id,cutting_order_id,color,size,bundle_count,piece_qty,sort_no)
			VALUES($1,$2,$3,$4,$5,1,$6,1)`, p.TenantID, detailID, cuttingOrderID, d.color, d.size, d.qty); err != nil {
			return err
		}
		bundleID := platformNewID()
		if _, err := dualwrite.ExecBothResult(ctx, tx, `INSERT INTO bundle(tenant_id,id,work_order_id,cutting_detail_id,bundle_no,bed_no,color,size,
			original_qty,current_qty,status,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$9,'active',$10)`,
			p.TenantID, bundleID, bed.WorkOrderID, detailID, d.bundleNo, d.bedNo, d.color, d.size, d.qty, now); err != nil {
			return err
		}
		parts := d.parts
		if len(parts) == 0 {
			parts = []string{"整件"}
		}
		firstTicketID := ""
		for pi, partName := range parts {
			partCode := fmt.Sprintf("P%d", pi+1)
			partName = strings.TrimSpace(partName)
			if len(parts) == 1 && partName == "整件" {
				partCode = "whole"
			}
			partID := platformNewID()
			if _, err := dualwrite.ExecBothResult(ctx, tx, `INSERT INTO bundle_part(tenant_id,id,bundle_id,part_code,part_name,sort_no,qty,status,
				created_at,created_by,created_node,updated_at,updated_by,updated_node)
				VALUES($1,$2,$3,$4,$5,$6,$7,'active',$8,$9,$10,$8,$9,$10)`,
				p.TenantID, partID, bundleID, partCode, partName, pi+1, d.qty, now, p.UserID, api.Config.NodeID); err != nil {
				return err
			}
			ticketID := platformNewID()
			if firstTicketID == "" {
				firstTicketID = ticketID
			}
			publicCode, err := nextTicketPublicCode(ctx, qtx(tx), p.TenantID, bed.WorkOrderID, d.color, d.bundleNo, partName, pi+1)
			if err != nil {
				return err
			}
			if _, err := dualwrite.ExecBothResult(ctx, tx, `INSERT INTO ticket(tenant_id,id,bundle_id,bundle_part_id,part_code,part_name,public_code,
				signature_key_id,payload_hash,status,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,'scene',md5($8),'active',$9)`,
				p.TenantID, ticketID, bundleID, partID, partCode, partName, publicCode, d.bundleNo, now); err != nil {
				return err
			}
			tc++
		}
		if _, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_bundle_detail SET bundle_id=$3,ticket_id=$4,updated_at=$5,updated_by=$6,updated_node=$7
			WHERE tenant_id=$1 AND id=$2`, p.TenantID, d.id, bundleID, firstTicketID, now, p.UserID, api.Config.NodeID); err != nil {
			return err
		}
	}
	if _, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_bed SET status='published',updated_at=$3,updated_by=$4,updated_node=$5
		WHERE tenant_id=$1 AND id=$2`, p.TenantID, bedID, now, p.UserID, api.Config.NodeID); err != nil {
		return err
	}
	if _, err := dualwrite.ExecBothResult(ctx, tx, `UPDATE cutting_sheet SET status='published',updated_at=$3,updated_by=$4,updated_node=$5
		WHERE tenant_id=$1 AND id=$2`, p.TenantID, sheetID, now, p.UserID, api.Config.NodeID); err != nil {
		return err
	}
	if err := httpapi.Audit(ctx, qtx(tx), p, api.Config.NodeID, "publish_cutting_sheet", "cutting_sheet", sheetID, nil,
		map[string]any{"bed_id": bedID, "published": len(list), "tickets": tc}, ""); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	*bundleCount, *ticketCount = int64(len(list)), tc
	return nil
}

/* 手机扫码统一使用 /s/{tenant_code}/{public_code} 链接；未发布或缺少公开码时返回空串以回退旧载荷。 */
func buildCuttingScanPayload(r *http.Request, configuredBase, tenantCode, publicCode string) string {
	publicCode = strings.TrimSpace(publicCode)
	tenantCode = strings.TrimSpace(tenantCode)
	if publicCode == "" || tenantCode == "" {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(configuredBase), "/")
	if base == "" && r != nil {
		host := r.Host
		if host != "" {
			scheme := "http"
			if forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); forwarded != "" {
				scheme = forwarded
			} else if r.TLS != nil {
				scheme = "https"
			}
			base = scheme + "://" + host
		}
	}
	if base == "" {
		return ""
	}
	return base + "/s/" + url.PathEscape(tenantCode) + "/" + url.PathEscape(publicCode)
}

/* 菲票码：制衣厂标识-工单号-颜色-扎号-部位。 */
func cleanTicketCodePart(value string) string {
	value = strings.TrimSpace(value)
	replacer := strings.NewReplacer(" ", "", "\t", "", "/", "-", "\\", "-", "|", "-", "_", "-")
	return replacer.Replace(value)
}

func ticketCodeHeader(ctx context.Context, tx pgx.Tx, tenantID, workOrderID string) (string, string, error) {
	var factory, workOrder string
	log.Printf("ticketCodeHeader: query tenant short_code tenant=%s", tenantID)
	if err := tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(short_code,''),id) FROM tenant WHERE id=$1`, tenantID).Scan(&factory); err != nil {
		return "", "", err
	}
	workOrder = "UNASSIGNED"
	if workOrderID != "" {
		log.Printf("ticketCodeHeader: query work order code workOrder=%s", workOrderID)
		if err := tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(work_order_code,''),id) FROM work_order WHERE tenant_id=$1 AND id=$2`, tenantID, workOrderID).Scan(&workOrder); err != nil {
			return "", "", err
		}
	}
	return cleanTicketCodePart(factory), cleanTicketCodePart(workOrder), nil
}

func buildTicketPublicCode(factory, workOrder, color, bundleNo, part string) string {
	return strings.Join([]string{
		cleanTicketCodePart(factory),
		cleanTicketCodePart(workOrder),
		cleanTicketCodePart(color),
		cleanTicketCodePart(bundleNo),
		cleanTicketCodePart(part),
	}, "-")
}

/* nextTicketPublicCode 生成全局唯一的业务菲票码，带数据库查重。 */
func nextTicketPublicCode(ctx context.Context, tx pgx.Tx, tenantID, workOrderID, color, bundleNo, part string, partIndex int) (string, error) {
	log.Printf("nextTicketPublicCode: tenant=%s workOrder=%s color=%s bundleNo=%s part=%s partIndex=%d", tenantID, workOrderID, color, bundleNo, part, partIndex)
	factory, workOrder, err := ticketCodeHeader(ctx, tx, tenantID, workOrderID)
	if err != nil {
		return "", err
	}
	base := buildTicketPublicCode(factory, workOrder, color, bundleNo, fmt.Sprintf("P%d-%s", partIndex, part))
	candidate := base
	for suffix := 2; ; suffix++ {
		var exists int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM ticket WHERE tenant_id=$1 AND public_code=$2`, tenantID, candidate).Scan(&exists); err != nil {
			return "", err
		}
		if exists == 0 {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", base, suffix)
	}
}

/* RegenerateTicketCodesForWorkOrder 在工单关联建立后，把未归属时生成的菲票码换成带工单号的正式码。 */
func RegenerateTicketCodesForWorkOrder(ctx context.Context, tx *dualwrite.Tx, p auth.Principal, workOrderID string, bundleIDs []string) error {
	if workOrderID == "" || len(bundleIDs) == 0 {
		return nil
	}
	log.Printf("RegenerateTicketCodesForWorkOrder: workOrder=%s bundles=%d", workOrderID, len(bundleIDs))
	factory, workOrder, err := ticketCodeHeader(ctx, qtx(tx), p.TenantID, workOrderID)
	if err != nil {
		return err
	}
	rows, err := qtx(tx).Query(ctx, `SELECT t.id,b.color,b.bundle_no,t.part_code,t.part_name
		FROM ticket t JOIN bundle b ON b.tenant_id=t.tenant_id AND b.id=t.bundle_id
		WHERE t.tenant_id=$1 AND b.id = ANY($2::text[])`, p.TenantID, bundleIDs)
	if err != nil {
		return err
	}
	type ticketRow struct{ id, color, bundleNo, partCode, partName string }
	list := []ticketRow{}
	for rows.Next() {
		var item ticketRow
		if err := rows.Scan(&item.id, &item.color, &item.bundleNo, &item.partCode, &item.partName); err != nil {
			rows.Close()
			return err
		}
		list = append(list, item)
	}
	rows.Close()
	for _, item := range list {
		base := buildTicketPublicCode(factory, workOrder, item.color, item.bundleNo, item.partCode+"-"+item.partName)
		candidate := base
		for suffix := 2; ; suffix++ {
			var exists int
			if err := qtx(tx).QueryRow(ctx, `SELECT COUNT(*) FROM ticket WHERE tenant_id=$1 AND public_code=$2 AND id<>$3`, p.TenantID, candidate, item.id).Scan(&exists); err != nil {
				return err
			}
			if exists == 0 {
				break
			}
			candidate = fmt.Sprintf("%s-%d", base, suffix)
		}
		if err := dualwrite.ExecBoth(ctx, tx, `UPDATE ticket SET public_code=$3 WHERE tenant_id=$1 AND id=$2`, p.TenantID, item.id, candidate); err != nil {
			return err
		}
	}
	return nil
}

/* GenerateBundlesForWorkOrder 为已关联生产工单的裁床床次生成扎号与菲票。
 * 裁床单可以先发布、后关联工单；关联建立时调用本函数即可补齐 bundle。 */
func GenerateBundlesForWorkOrder(ctx context.Context, tx *dualwrite.Tx, p auth.Principal, nodeID, workOrderID string, bedIDs []string) (int64, int64, error) {
	if len(bedIDs) == 0 {
		return 0, 0, nil
	}
	log.Printf("GenerateBundlesForWorkOrder: tenant=%s workOrder=%s beds=%d", p.TenantID, workOrderID, len(bedIDs))
	if workOrderID != "" {
		var woStatus string
		if err := qtx(tx).QueryRow(ctx, `SELECT status FROM work_order WHERE tenant_id=$1 AND id=$2`, p.TenantID, workOrderID).Scan(&woStatus); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return 0, 0, httpapi.Error(http.StatusNotFound, "NOT_FOUND", "关联工单不存在")
			}
			return 0, 0, err
		}
	}
	log.Printf("GenerateBundlesForWorkOrder: query bundle details beds=%v", bedIDs)
	rows, err := qtx(tx).Query(ctx, `SELECT d.id,d.size,d.bundle_no,d.piece_qty,d.color,COALESCE(d.bed_no,''),COALESCE(d.parts::text,'[]'),
		COALESCE(b.marker_no,''),b.fabric_layers,b.cut_qty,COALESCE(b.bundle_range,''),COALESCE(b.size_ratio::text,'[]')
		FROM cutting_bundle_detail d JOIN cutting_bed b ON b.tenant_id=d.tenant_id AND b.id=d.bed_id
		WHERE d.tenant_id=$1 AND d.bundle_id IS NULL AND d.bed_id = ANY($2::text[])
		ORDER BY d.sort_no,d.id`, p.TenantID, bedIDs)
	if err != nil {
		return 0, 0, err
	}
	type drow struct {
		id, size, bundleNo, color, bedNo, markerNo, bundleRange, sizeRatio string
		qty, fabricLayers, cutQty                                          int64
		parts                                                              []string
	}
	list := []drow{}
	for rows.Next() {
		var d drow
		var partsRaw string
		if err := rows.Scan(&d.id, &d.size, &d.bundleNo, &d.qty, &d.color, &d.bedNo, &partsRaw, &d.markerNo, &d.fabricLayers, &d.cutQty, &d.bundleRange, &d.sizeRatio); err != nil {
			rows.Close()
			return 0, 0, err
		}
		d.parts = parseParts(partsRaw)
		list = append(list, d)
	}
	rows.Close()
	log.Printf("GenerateBundlesForWorkOrder: details=%d", len(list))
	now := platformNow()
	ticketCount := int64(0)
	for _, d := range list {
		var cuttingOrderID string
		log.Printf("GenerateBundlesForWorkOrder: ensure cutting_order bedNo=%s workOrder=%s", d.bedNo, workOrderID)
		err := qtx(tx).QueryRow(ctx, `SELECT id FROM cutting_order WHERE tenant_id=$1 AND bed_no=$3::text AND (($2::text='' AND work_order_id IS NULL) OR work_order_id=$2::text)`, p.TenantID, workOrderID, d.bedNo).Scan(&cuttingOrderID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, err
		}
		if errors.Is(err, pgx.ErrNoRows) {
			cuttingOrderID = platformNewID()
			cuttingNo := "CB-" + d.bedNo + "-" + workOrderID
			if workOrderID == "" {
				cuttingNo = "CB-" + d.bedNo + "-UNASSIGNED-" + d.id
			}
			log.Printf("GenerateBundlesForWorkOrder: insert cutting_order cuttingNo=%s workOrder=%s", cuttingNo, workOrderID)
			if err := dualwrite.ExecBoth(ctx, tx, `INSERT INTO cutting_order(tenant_id,id,cutting_no,work_order_id,cutting_date,bed_no,marker_no,
				fabric_layers,cut_qty,bundle_range,size_ratio,status,created_at,created_by,created_node,updated_at,updated_by,updated_node)
				VALUES($1::text,$2::text,$3::text,NULLIF($4::text,''),$5,$6::text,NULLIF($7::text,''),$8,$9,NULLIF($10::text,''),$11::jsonb,'draft',$12,$13::text,$14::text,$12,$13::text,$14::text)`,
				p.TenantID, cuttingOrderID, cuttingNo, workOrderID, now, d.bedNo, d.markerNo,
				d.fabricLayers, d.cutQty, d.bundleRange, d.sizeRatio, now, p.UserID, nodeID); err != nil {
				log.Printf("GenerateBundlesForWorkOrder: insert cutting_order failed: %v", err)
				return 0, 0, err
			}
		}
		detailID := platformNewID()
		log.Printf("GenerateBundlesForWorkOrder: insert cutting_detail detail=%s order=%s", detailID, cuttingOrderID)
		if err := dualwrite.ExecBoth(ctx, tx, `INSERT INTO cutting_detail(tenant_id,id,cutting_order_id,color,size,bundle_count,piece_qty,sort_no)
			VALUES($1::text,$2::text,$3::text,$4::text,$5::text,1,$6,1)`, p.TenantID, detailID, cuttingOrderID, d.color, d.size, d.qty); err != nil {
			log.Printf("GenerateBundlesForWorkOrder: insert cutting_detail failed: %v", err)
			return 0, 0, err
		}
		bundleNo := d.bundleNo
		bundleID := platformNewID()
		log.Printf("GenerateBundlesForWorkOrder: insert bundle bundleNo=%s", bundleNo)
		if err := dualwrite.ExecBoth(ctx, tx, `INSERT INTO bundle(tenant_id,id,work_order_id,cutting_detail_id,bundle_no,bed_no,color,size,
			original_qty,current_qty,status,created_at) VALUES($1::text,$2::text,NULLIF($3::text,''),$4::text,$5::text,$6::text,$7::text,$8::text,$9,$9,'active',$10)`,
			p.TenantID, bundleID, workOrderID, detailID, bundleNo, d.bedNo, d.color, d.size, d.qty, now); err != nil {
			log.Printf("GenerateBundlesForWorkOrder: insert bundle failed: %v", err)
			return 0, 0, err
		}
		log.Printf("GenerateBundlesForWorkOrder: create bundle bundleNo=%s color=%s size=%s qty=%d", bundleNo, d.color, d.size, d.qty)
		parts := d.parts
		if len(parts) == 0 {
			parts = []string{"整件"}
		}
		firstTicketID := ""
		for pi, partName := range parts {
			partCode := fmt.Sprintf("P%d", pi+1)
			partName = strings.TrimSpace(partName)
			if len(parts) == 1 && partName == "整件" {
				partCode = "whole"
			}
			partID := platformNewID()
			if err := dualwrite.ExecBoth(ctx, tx, `INSERT INTO bundle_part(tenant_id,id,bundle_id,part_code,part_name,sort_no,qty,status,
				created_at,created_by,created_node,updated_at,updated_by,updated_node)
				VALUES($1,$2,$3,$4,$5,$6,$7,'active',$8,$9,$10,$8,$9,$10)`,
				p.TenantID, partID, bundleID, partCode, partName, pi+1, d.qty, now, p.UserID, nodeID); err != nil {
				return 0, 0, err
			}
			ticketID := platformNewID()
			if firstTicketID == "" {
				firstTicketID = ticketID
			}
			publicCode, err := nextTicketPublicCode(ctx, qtx(tx), p.TenantID, workOrderID, d.color, bundleNo, partName, pi+1)
			if err != nil {
				return 0, 0, err
			}
			if err := dualwrite.ExecBoth(ctx, tx, `INSERT INTO ticket(tenant_id,id,bundle_id,bundle_part_id,part_code,part_name,public_code,
				signature_key_id,payload_hash,status,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,'scene',md5($8),'active',$9)`,
				p.TenantID, ticketID, bundleID, partID, partCode, partName, publicCode, d.bundleNo, now); err != nil {
				return 0, 0, err
			}
			ticketCount++
		}
		if err := dualwrite.ExecBoth(ctx, tx, `UPDATE cutting_bundle_detail SET bundle_id=$3,ticket_id=$4,updated_at=$5,updated_by=$6,updated_node=$7
			WHERE tenant_id=$1 AND id=$2`, p.TenantID, d.id, bundleID, firstTicketID, now, p.UserID, nodeID); err != nil {
			return 0, 0, err
		}
	}
	return int64(len(list)), ticketCount, nil
}

/* ---------- 助手 ---------- */

type bedRow struct {
	ID, WorkOrderID, ProjectID, StyleNo, StyleName, CustomerName, Color, BedNo, MarkerNo, BundleRange, CutterID, ReviewerID, Remark string
	FabricLayers, CutQty                                                                                                            int64
	SizeRatio                                                                                                                       []map[string]any
	Status                                                                                                                          string
}

func loadBed(r *http.Request, api *httpapi.API, p auth.Principal, sheetID, bedID string) (*bedRow, error) {
	return loadBedCtx(r.Context(), api, p, sheetID, bedID)
}

func loadBedCtx(ctx context.Context, api *httpapi.API, p auth.Principal, sheetID, bedID string) (*bedRow, error) {
	var b bedRow
	var sizeRatio string
	err := api.DBW.QueryRow(ctx, `SELECT b.id,COALESCE(b.work_order_id,''),COALESCE(b.project_id,''),b.style_no,
		COALESCE(b.style_name,''),COALESCE(c.name,''),b.color,b.bed_no,COALESCE(b.marker_no,''),b.fabric_layers,b.cut_qty,
		COALESCE(b.bundle_range,''),b.size_ratio::text,COALESCE(b.cutter_id,''),COALESCE(b.reviewer_id,''),COALESCE(b.remark,''),b.status
		FROM cutting_bed b LEFT JOIN customer c ON c.tenant_id=b.tenant_id AND c.id=b.customer_id
		WHERE b.tenant_id=$1 AND b.id=$2 AND b.sheet_id=$3`, p.TenantID, bedID, sheetID).Scan(&b.ID, &b.WorkOrderID,
		&b.ProjectID, &b.StyleNo, &b.StyleName, &b.CustomerName, &b.Color, &b.BedNo, &b.MarkerNo, &b.FabricLayers,
		&b.CutQty, &b.BundleRange, &sizeRatio, &b.CutterID, &b.ReviewerID, &b.Remark, &b.Status)
	if err == pgx.ErrNoRows {
		return nil, httpapi.Error(http.StatusNotFound, "NOT_FOUND", "床次行不存在或不属于该裁床单")
	}
	if err != nil {
		return nil, err
	}
	b.SizeRatio = parseSizeRatio(sizeRatio)
	return &b, nil
}

func insertBed(r *http.Request, tx *dualwrite.Tx, p auth.Principal, nodeID, sheetID string, b bedInput, now int64) error {
	id := b.ID
	if id == "" {
		id = platformNewID()
	}
	if b.StyleNo == "" || b.Color == "" || b.BedNo == "" {
		return httpapi.Error(http.StatusBadRequest, "CUTTING_BED_REQUIRED", "款号、颜色、床次为必填")
	}
	err := dualwrite.ExecBoth(r.Context(), tx, `INSERT INTO cutting_bed(tenant_id,id,sheet_id,work_order_id,project_id,style_no,style_name,
		customer_id,color,bed_no,marker_no,fabric_layers,cut_qty,bundle_range,size_ratio,cutter_id,reviewer_id,remark,sort_no,status,
		created_at,created_by,created_node,updated_at,updated_by,updated_node)
		VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,NULLIF($7,''),NULLIF($8,''),$9,$10,NULLIF($11,''),$12,$13,
		NULLIF($14,''),$15::jsonb,NULLIF($16,''),NULLIF($17,''),NULLIF($18,''),$19,'draft',$20,$21,$22,$20,$21,$22)`,
		p.TenantID, id, sheetID, b.WorkOrderID, b.ProjectID, b.StyleNo, b.StyleName, b.CustomerID, b.Color, b.BedNo,
		b.MarkerNo, b.FabricLayers, b.CutQty, b.BundleRange, jsonString(b.SizeRatio), b.CutterID, b.ReviewerID,
		b.Remark, b.SortNo, now, p.UserID, nodeID)
	return err
}

func saveDraft(r *http.Request, api *httpapi.API, p auth.Principal, bed *bedRow, rows []detailInput) error {
	now := platformNow()
	if rows == nil {
		rows = []detailInput{}
	}
	draftSQL := `INSERT INTO cutting_bed_draft(tenant_id,id,bed_id,payload,saved_at)
		VALUES($1,$2,$3,$4::jsonb,$5) ON CONFLICT(tenant_id,bed_id) DO UPDATE SET payload=EXCLUDED.payload,
		saved_at=EXCLUDED.saved_at,version=cutting_bed_draft.version+1`
	args := []any{p.TenantID, platformNewID(), bed.ID, jsonString(rows), now}
	if api.Writer != nil && api.Store != nil && api.Store.Plain != nil && api.Store.Secure != nil {
		tx, err := beginTx(r.Context(), api, p.TenantID)
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		if err := dualwrite.ExecBoth(r.Context(), tx, draftSQL, args...); err != nil {
			return err
		}
		return tx.Commit(r.Context())
	}
	_, err := api.DBW.Exec(r.Context(), draftSQL, args...)
	if err != nil {
		return err
	}
	/* 草稿汇总只回显到前端，不写正式业务字段：调用方通过返回值呈现 */
	return nil
}

func generateDetails(bed *bedRow) []detailInput {
	rows := []detailInput{}
	bundleNos := expandBundleRange(bed.BundleRange)
	if len(bundleNos) == 0 && bed.CutQty > 0 {
		for i := int64(1); i <= bed.CutQty; i++ {
			bundleNos = append(bundleNos, fmt.Sprintf("%d", i))
		}
	}
	sizes := []string{}
	for _, sr := range bed.SizeRatio {
		if s, ok := sr["size"].(string); ok && s != "" {
			sizes = append(sizes, s)
		}
	}
	if len(sizes) == 0 {
		sizes = []string{"S", "M", "L", "XL"}
	}
	perBundle := int64(1)
	if bed.FabricLayers > 0 {
		perBundle = bed.FabricLayers
	}
	for idx, no := range bundleNos {
		rows = append(rows, detailInput{Size: sizes[idx%len(sizes)], BundleNo: no, PieceQty: perBundle,
			Parts: []string{}, WorkOrderNo: bed.WorkOrderID, StyleNo: bed.StyleNo, Color: bed.Color,
			BedNo: bed.BedNo, SortNo: idx + 1})
	}
	return rows
}

func expandBundleRange(raw string) []string {
	out := []string{}
	for _, seg := range strings.Split(raw, ",") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		parts := strings.SplitN(seg, "~", 2)
		if len(parts) == 2 {
			a, errA := strconv.Atoi(strings.TrimSpace(parts[0]))
			b, errB := strconv.Atoi(strings.TrimSpace(parts[1]))
			if errA == nil && errB == nil && b >= a && b-a < 1000 {
				for i := a; i <= b; i++ {
					out = append(out, strconv.Itoa(i))
				}
				continue
			}
		}
		out = append(out, seg)
	}
	return out
}

func summarizeBundleRange(rows []detailInput) string {
	if len(rows) == 0 {
		return ""
	}
	nums := []int{}
	others := []string{}
	for _, d := range rows {
		if n, err := strconv.Atoi(strings.TrimSpace(d.BundleNo)); err == nil {
			nums = append(nums, n)
		} else {
			others = append(others, strings.TrimSpace(d.BundleNo))
		}
	}
	sort.Ints(nums)
	segments := []string{}
	for i := 0; i < len(nums); {
		j := i
		for j+1 < len(nums) && nums[j+1] == nums[j]+1 {
			j++
		}
		if i == j {
			segments = append(segments, strconv.Itoa(nums[i]))
		} else {
			segments = append(segments, fmt.Sprintf("%d~%d", nums[i], nums[j]))
		}
		i = j + 1
	}
	segments = append(segments, others...)
	return strings.Join(segments, ",")
}

func summarizeSizeRatio(rows []detailInput) []map[string]any {
	bySize := map[string]int64{}
	order := []string{}
	for _, d := range rows {
		if d.Size == "" {
			continue
		}
		if _, ok := bySize[d.Size]; !ok {
			order = append(order, d.Size)
		}
		bySize[d.Size] += d.PieceQty
	}
	out := []map[string]any{}
	for _, s := range order {
		out = append(out, map[string]any{"size": s, "qty": bySize[s]})
	}
	return out
}

func parseSizeRatio(raw string) []map[string]any {
	var v []map[string]any
	if json.Unmarshal([]byte(raw), &v) != nil || v == nil {
		return []map[string]any{}
	}
	return v
}

func parseParts(raw string) []string {
	var v []string
	if json.Unmarshal([]byte(raw), &v) != nil || v == nil {
		return []string{}
	}
	seen := map[string]bool{}
	out := []string{}
	for _, item := range v {
		name := strings.TrimSpace(item)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}
