package production

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	xlwt "github.com/LaoQi/xlwt-go"
	"github.com/xuri/excelize/v2"
)

const defaultImportTemplateCode = "PRODUCT_PROCESS_DEFAULT"

var importTemplateFieldOrder = []string{"query_code", "product_code", "short_code", "style_name", "sequence_no", "process_name", "unit_price", "description"}

type importTemplateInput struct {
	Version         int64               `json:"version"`
	Code            string              `json:"code"`
	Name            string              `json:"name"`
	JobType         string              `json:"job_type"`
	PatternCode     string              `json:"pattern_code"`
	Description     string              `json:"description"`
	SheetName       string              `json:"sheet_name"`
	HeaderRow       int                 `json:"header_row"`
	ColumnMapping        map[string][]string `json:"column_mapping"`
	RequiredColumns      []string            `json:"required_columns"`
	RequiredDataColumns  []string            `json:"required_data_columns"`
	SampleRows           [][]string          `json:"sample_rows"`
	FileTypes       []string            `json:"file_types"`
	Status          string              `json:"status"`
	IsDefault       bool                `json:"is_default"`
}

type importTemplateRecord struct {
	ID              string
	Code            string
	Name            string
	JobType         string
	PatternCode     string
	Description     string
	SheetName       string
	HeaderRow       int
	ColumnMapping       map[string][]string
	RequiredColumns     []string
	RequiredDataColumns []string
	SampleRows          [][]string
	FileTypes       []string
	Status          string
	IsDefault       bool
	Version         int64
}

func decodeStringArray(raw []byte) []string {
	var values []string
	if json.Unmarshal(raw, &values) == nil {
		return values
	}
	var value string
	if json.Unmarshal(raw, &value) == nil {
		for _, item := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == '\n' }) {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				values = append(values, trimmed)
			}
		}
	}
	return values
}

func decodeColumnMapping(raw []byte) map[string][]string {
	result := map[string][]string{}
	var aliasMap map[string][]string
	if json.Unmarshal(raw, &aliasMap) == nil {
		for key, aliases := range aliasMap {
			result[strings.TrimSpace(key)] = decodeStringArray([]byte(mustJSON(aliases)))
		}
		return result
	}
	var valueMap map[string]string
	if json.Unmarshal(raw, &valueMap) == nil {
		for key, value := range valueMap {
			result[strings.TrimSpace(key)] = decodeStringArray([]byte(mustJSON(value)))
		}
	}
	return result
}

func mustJSON(value any) string {
	body, _ := json.Marshal(value)
	return string(body)
}

func decodeSampleRows(raw []byte) [][]string {
	var rows [][]string
	if json.Unmarshal(raw, &rows) == nil {
		return rows
	}
	return nil
}

func scanImportTemplate(scanner interface{ Scan(...any) error }) (importTemplateRecord, error) {
	var item importTemplateRecord
	var mappingJSON, requiredJSON, requiredDataJSON, sampleJSON, fileTypesJSON string
	err := scanner.Scan(
		&item.ID, &item.Code, &item.Name, &item.JobType, &item.PatternCode, &item.Description, &item.SheetName, &item.HeaderRow,
		&mappingJSON, &requiredJSON, &requiredDataJSON, &sampleJSON, &fileTypesJSON, &item.Status, &item.IsDefault, &item.Version,
	)
	if err != nil {
		return item, err
	}
	item.ColumnMapping = decodeColumnMapping([]byte(mappingJSON))
	item.RequiredColumns = decodeStringArray([]byte(requiredJSON))
	item.RequiredDataColumns = decodeStringArray([]byte(requiredDataJSON))
	item.SampleRows = decodeSampleRows([]byte(sampleJSON))
	item.FileTypes = decodeStringArray([]byte(fileTypesJSON))
	return item, nil
}

func loadImportTemplate(ctx context.Context, api *httpapi.API, tenantID, id string) (importTemplateRecord, error) {
	return scanImportTemplate(api.DBW.QueryRow(ctx, `SELECT id,code,name,job_type,pattern_code,COALESCE(description,''),COALESCE(sheet_name,''),header_row,
		column_mapping::text,required_columns::text,required_data_columns::text,sample_rows::text,file_types::text,status,is_default,version
		FROM import_template WHERE tenant_id=$1 AND id=$2`, tenantID, id))
}

func defaultImportTemplate(ctx context.Context, api *httpapi.API, tenantID, jobType string) (importTemplateRecord, error) {
	return scanImportTemplate(api.DBW.QueryRow(ctx, `SELECT id,code,name,job_type,pattern_code,COALESCE(description,''),COALESCE(sheet_name,''),header_row,
		column_mapping::text,required_columns::text,required_data_columns::text,sample_rows::text,file_types::text,status,is_default,version
		FROM import_template WHERE tenant_id=$1 AND job_type=$2 AND status='active'
		ORDER BY is_default DESC, created_at LIMIT 1`, tenantID, jobType))
}

func normalizedFileTypes(values []string) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, value := range append(values, "xlsx", "xls") {
		ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(value), "."))
		if ext == "" || seen[ext] || (ext != "xlsx" && ext != "xls") {
			continue
		}
		seen[ext] = true
		result = append(result, ext)
	}
	return result
}

func normalizeImportTemplateInput(in *importTemplateInput) error {
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	in.JobType = strings.TrimSpace(in.JobType)
	if in.JobType == "" {
		in.JobType = productProcessSheetJobType
	}
	in.PatternCode = strings.TrimSpace(in.PatternCode)
	if in.PatternCode == "" {
		in.PatternCode = defaultImportPatternCode
	}
	validPattern := false
	for _, pattern := range importPatternList {
		if pattern.Code == in.PatternCode {
			validPattern = true
			break
		}
	}
	if !validPattern {
		return httpapi.Error(400, "VALIDATION_ERROR", "输入文件模式不存在")
	}
	in.SheetName = strings.TrimSpace(in.SheetName)
	if in.HeaderRow < 1 {
		in.HeaderRow = 1
	}
	if in.Code == "" || in.Name == "" {
		return httpapi.Error(400, "VALIDATION_ERROR", "模板编码和名称必填")
	}
	if in.ColumnMapping == nil {
		in.ColumnMapping = map[string][]string{}
	}
	for key, aliases := range in.ColumnMapping {
		clean := []string{}
		for _, alias := range aliases {
			if value := strings.TrimSpace(alias); value != "" {
				clean = append(clean, value)
			}
		}
		if len(clean) == 0 {
			delete(in.ColumnMapping, key)
		} else {
			in.ColumnMapping[strings.TrimSpace(key)] = clean
		}
	}
	if len(in.ColumnMapping["product_code"]) == 0 || len(in.ColumnMapping["process_name"]) == 0 {
		return httpapi.Error(400, "VALIDATION_ERROR", "列映射至少包含款号和工序名称")
	}
	if len(in.RequiredColumns) == 0 {
		in.RequiredColumns = []string{"sequence_no", "process_name"}
	}
	allowedFilter := map[string]bool{}
	for _, key := range importTemplateFieldOrder {
		allowedFilter[key] = true
	}
	filterFields := []string{}
	filterSeen := map[string]bool{}
	for _, key := range in.RequiredDataColumns {
		key = strings.TrimSpace(key)
		if allowedFilter[key] && !filterSeen[key] {
			filterSeen[key] = true
			filterFields = append(filterFields, key)
		}
	}
	in.RequiredDataColumns = filterFields
	if len(in.SampleRows) == 0 {
		header := []string{}
		for _, key := range importTemplateFieldOrder {
			if aliases := in.ColumnMapping[key]; len(aliases) > 0 {
				header = append(header, aliases[0])
			}
		}
		in.SampleRows = [][]string{header}
	}
	in.FileTypes = normalizedFileTypes(in.FileTypes)
	if in.Status == "" {
		in.Status = "active"
	}
	if in.Status != "active" && in.Status != "disabled" {
		return httpapi.Error(400, "VALIDATION_ERROR", "模板状态只能为 active 或 disabled")
	}
	return nil
}

func importTemplateMap(item importTemplateRecord) map[string]any {
	return map[string]any{
		"id": item.ID, "code": item.Code, "name": item.Name, "job_type": item.JobType,
		"pattern_code": item.PatternCode,
		"description": item.Description, "sheet_name": item.SheetName, "header_row": item.HeaderRow,
		"column_mapping": item.ColumnMapping, "required_columns": item.RequiredColumns,
		"required_data_columns": item.RequiredDataColumns,
		"sample_rows": item.SampleRows, "file_types": item.FileTypes, "status": item.Status,
		"is_default": item.IsDefault, "version": item.Version,
	}
}

func defaultProductProcessTemplate() importTemplateRecord {
	return importTemplateRecord{
		ID: "default", Code: defaultImportTemplateCode, Name: "产品工序表默认模板",
		JobType: productProcessSheetJobType, PatternCode: defaultImportPatternCode, SheetName: "工序表", HeaderRow: 1,
		ColumnMapping: map[string][]string{
			"query_code":   {"查询码", "query_code"},
			"product_code": {"款号", "product_code", "style_no"},
			"short_code":   {"款号简称", "short_code"},
			"style_name":   {"款式", "style_name"},
			"sequence_no":  {"工序号", "sequence_no"},
			"process_name": {"工序名称", "process_name"},
			"unit_price":   {"单价", "unit_price"},
			"description":  {"工序描述", "description", "work_instruction"},
		},
		RequiredColumns:     []string{"sequence_no", "process_name"},
		RequiredDataColumns: []string{},
		SampleRows: [][]string{
			{"F001-1-", "DEMO001", "F001", "示例款式", "1", "四线合整件", "0.8", "示例工序描述"},
		},
		FileTypes: []string{"xlsx", "xls"}, Status: "active", IsDefault: true, Version: 1,
	}
}

func templateHeaderRow(item importTemplateRecord) []string {
	header := []string{}
	for _, key := range importTemplateFieldOrder {
		if aliases := item.ColumnMapping[key]; len(aliases) > 0 {
			header = append(header, aliases[0])
		}
	}
	return header
}

func writeImportTemplateFile(w http.ResponseWriter, item importTemplateRecord, format string) error {
	rows := [][]string{}
	if item.HeaderRow > 1 {
		for i := 1; i < item.HeaderRow; i++ {
			rows = append(rows, []string{})
		}
	}
	rows = append(rows, templateHeaderRow(item))
	rows = append(rows, item.SampleRows...)
	sheetName := item.SheetName
	if sheetName == "" {
		sheetName = "导入模板"
	}
	format = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), "."))
	if format == "" {
		format = "xlsx"
	}
	if format != "xlsx" && format != "xls" {
		return httpapi.Error(400, "VALIDATION_ERROR", "模板格式只支持 xlsx 或 xls")
	}
	filename := strings.TrimSuffix(filepath.Base(item.Code), filepath.Ext(item.Code)) + "." + format
	if format == "xls" {
		book := xlwt.NewWorkbook()
		sheet, err := book.AddSheet(sheetName)
		if err != nil {
			return err
		}
		for r, row := range rows {
			for c, value := range row {
				if err := sheet.Write(r, c, value); err != nil {
					return err
				}
			}
		}
		w.Header().Set("Content-Type", "application/vnd.ms-excel")
		w.Header().Set("Content-Disposition", "attachment; filename="+filename)
		return book.Save(w)
	}
	book := excelize.NewFile()
	defer book.Close()
	book.SetSheetName(book.GetSheetName(0), sheetName)
	for r, row := range rows {
		values := make([]any, len(row))
		for c, value := range row {
			values[c] = value
		}
		cell, err := excelize.CoordinatesToCellName(1, r+1)
		if err != nil {
			return err
		}
		if err := book.SetSheetRow(sheetName, cell, &values); err != nil {
			return err
		}
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", "attachment; filename="+filename)
	return book.Write(w)
}

func registerImportTemplates(api *httpapi.API) {
	api.Handle("GET /api/v1/import-templates", "settings:read,product:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		rows, err := api.DBW.Query(r.Context(), `SELECT id,code,name,job_type,pattern_code,COALESCE(description,''),COALESCE(sheet_name,''),header_row,
			column_mapping::text,required_columns::text,required_data_columns::text,sample_rows::text,file_types::text,status,is_default,version
			FROM import_template WHERE tenant_id=$1 ORDER BY is_default DESC,name`, p.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			item, err := scanImportTemplate(rows)
			if err != nil {
				return err
			}
			items = append(items, importTemplateMap(item))
		}
		return httpapi.JSON(w, 200, map[string]any{"items": items})
	})

	api.Handle("POST /api/v1/import-templates/preview", "settings:write,product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in struct {
			AttachmentID string `json:"attachment_id"`
			SheetName    string `json:"sheet_name"`
		}
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.AttachmentID == "" {
			return httpapi.Error(400, "VALIDATION_ERROR", "请先上传样板文件")
		}
		rows, sheets, selected, err := readSpreadsheetRows(r.Context(), api, p.TenantID, in.AttachmentID, in.SheetName)
		if err != nil {
			return err
		}
		preview := rows
		if len(preview) > 200 {
			preview = preview[:200]
		}
		for i, row := range preview {
			if len(row) > 40 {
				preview[i] = row[:40]
			}
		}
		return httpapi.JSON(w, 200, map[string]any{"sheets": sheets, "sheet_name": selected, "rows": preview, "total_rows": len(rows)})
	})

	api.Handle("POST /api/v1/import-templates", "settings:write,product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		var in importTemplateInput
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if err := normalizeImportTemplateInput(&in); err != nil {
			return err
		}
		tx, err := api.DBW.Begin(r.Context())
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		if in.IsDefault {
			if _, err := tx.Exec(r.Context(), "UPDATE import_template SET is_default=FALSE WHERE tenant_id=$1 AND job_type=$2", p.TenantID, in.JobType); err != nil {
				return err
			}
		}
		id, now := platform.ID(), platform.Now()
		_, err = tx.Exec(r.Context(), `INSERT INTO import_template(tenant_id,id,code,name,job_type,pattern_code,description,sheet_name,header_row,column_mapping,required_columns,required_data_columns,sample_rows,file_types,status,is_default,created_at,created_by,created_node,updated_at,updated_by,updated_node)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$17,$18,$19)`,
			p.TenantID, id, in.Code, in.Name, in.JobType, in.PatternCode, in.Description, in.SheetName, in.HeaderRow,
			mustJSON(in.ColumnMapping), mustJSON(in.RequiredColumns), mustJSON(in.RequiredDataColumns), mustJSON(in.SampleRows), mustJSON(in.FileTypes), in.Status, in.IsDefault,
			now, p.UserID, api.Config.NodeID)
		if err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), tx, p, api.Config.NodeID, "create", "import_template", id, nil, in, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 201, map[string]any{"id": id, "version": 1, "status": in.Status})
	})

	api.Handle("PATCH /api/v1/import-templates/{id}", "settings:write,product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		current, err := loadImportTemplate(r.Context(), api, p.TenantID, r.PathValue("id"))
		if err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入模板不存在")
		}
		var in importTemplateInput
		if err := httpapi.Decode(r, &in); err != nil {
			return err
		}
		if in.Version == 0 {
			return httpapi.Error(400, "VALIDATION_ERROR", "版本号必填")
		}
		if err := normalizeImportTemplateInput(&in); err != nil {
			return err
		}
		if in.JobType != current.JobType && current.IsDefault {
			return httpapi.Error(400, "VALIDATION_ERROR", "默认模板不能修改业务类型")
		}
		tx, err := api.DBW.Begin(r.Context())
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		var latest int64
		if err := tx.QueryRow(r.Context(), "SELECT version FROM import_template WHERE tenant_id=$1 AND id=$2 FOR UPDATE", p.TenantID, current.ID).Scan(&latest); err != nil {
			return err
		}
		if latest != in.Version {
			return httpapi.Error(409, "VERSION_CONFLICT", "模板已变更")
		}
		if in.IsDefault {
			if _, err := tx.Exec(r.Context(), "UPDATE import_template SET is_default=FALSE WHERE tenant_id=$1 AND job_type=$2 AND id<>$3", p.TenantID, in.JobType, current.ID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(r.Context(), `UPDATE import_template SET code=$1,name=$2,job_type=$3,pattern_code=$4,description=$5,sheet_name=$6,header_row=$7,
			column_mapping=$8,required_columns=$9,required_data_columns=$10,sample_rows=$11,file_types=$12,status=$13,is_default=$14,version=$15,
			updated_at=$16,updated_by=$17,updated_node=$18 WHERE tenant_id=$19 AND id=$20`,
			in.Code, in.Name, in.JobType, in.PatternCode, in.Description, in.SheetName, in.HeaderRow,
			mustJSON(in.ColumnMapping), mustJSON(in.RequiredColumns), mustJSON(in.RequiredDataColumns), mustJSON(in.SampleRows), mustJSON(in.FileTypes), in.Status, in.IsDefault, latest+1,
			platform.Now(), p.UserID, api.Config.NodeID, p.TenantID, current.ID)
		if err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), tx, p, api.Config.NodeID, "update", "import_template", current.ID, current, in, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": current.ID, "version": latest + 1})
	})

	api.Handle("GET /api/v1/import-templates/{id}/download", "settings:read,product:read", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		item, err := loadImportTemplate(r.Context(), api, p.TenantID, r.PathValue("id"))
		if err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入模板不存在")
		}
		return writeImportTemplateFile(w, item, r.URL.Query().Get("format"))
	})

	api.Handle("POST /api/v1/import-templates/{id}/default", "settings:write,product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		item, err := loadImportTemplate(r.Context(), api, p.TenantID, r.PathValue("id"))
		if err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入模板不存在")
		}
		tx, err := api.DBW.Begin(r.Context())
		if err != nil {
			return err
		}
		defer tx.Rollback(r.Context())
		if _, err := tx.Exec(r.Context(), "UPDATE import_template SET is_default=FALSE WHERE tenant_id=$1 AND job_type=$2", p.TenantID, item.JobType); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), "UPDATE import_template SET is_default=TRUE WHERE tenant_id=$1 AND id=$2", p.TenantID, item.ID); err != nil {
			return err
		}
		if err := httpapi.Audit(r.Context(), tx, p, api.Config.NodeID, "set_default", "import_template", item.ID, nil, map[string]any{"job_type": item.JobType}, ""); err != nil {
			return err
		}
		if err := tx.Commit(r.Context()); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"id": item.ID, "is_default": true})
	})

	api.Handle("DELETE /api/v1/import-templates/{id}", "settings:write,product:write", func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		item, err := loadImportTemplate(r.Context(), api, p.TenantID, r.PathValue("id"))
		if err != nil {
			return httpapi.Error(404, "NOT_FOUND", "导入模板不存在")
		}
		if item.IsDefault {
			return httpapi.Error(409, "DEFAULT_TEMPLATE", "默认模板不能删除")
		}
		if _, err := api.DBW.Exec(r.Context(), "DELETE FROM import_template WHERE tenant_id=$1 AND id=$2", p.TenantID, item.ID); err != nil {
			return err
		}
		return httpapi.JSON(w, 200, map[string]any{"deleted": true})
	})
}
