package production

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"clothp/internal/auth"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	"github.com/extrame/xls"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"
)

const productProcessSheetJobType = "product_process_sheet"

type productProcessImportRow struct {
	RowNo         int
	ProductCode   string
	ShortCode     string
	StyleName     string
	RawStyleName  string
	SequenceNo    int
	SequenceLabel string
	SortKey       float64
	ProcessName   string
	UnitPrice     string
	Description   string
	QueryCode     string
	CustomerCode  string
	CustomerName  string
	Issue         string
}

type productImportOptions struct {
	CustomerCode string `json:"customer_code"`
	CustomerName string `json:"customer_name"`
	TemplateID   string `json:"template_id"`
	FileFormat   string `json:"file_format"`
}

type productImportGroup struct {
	ProductCode  string
	ShortCode    string
	StyleName    string
	ProductName  string
	CustomerCode string
	CustomerName string
	RowNo        int
	Rows         []productProcessImportRow
}

func normalizeHeader(value string) string {
	return strings.ToLower(strings.TrimSpace(strings.TrimPrefix(value, "\ufeff")))
}

func productProcessHeaderIndex(rows [][]string, template importTemplateRecord) (map[string]int, int) {
	start := template.HeaderRow - 1
	if start < 0 {
		start = 0
	}
	required := template.RequiredColumns
	if len(required) == 0 {
		required = []string{"sequence_no", "process_name"}
	}
	for i := start; i < len(rows) && i <= start+20; i++ {
		index := map[string]int{}
		for col, raw := range rows[i] {
			name := normalizeHeader(raw)
			if name == "" {
				continue
			}
			for key, aliases := range template.ColumnMapping {
				for _, alias := range aliases {
					if name == normalizeHeader(alias) {
						if _, exists := index[key]; !exists {
							index[key] = col
						}
					}
				}
			}
		}
		complete := true
		for _, key := range required {
			if _, ok := index[key]; !ok {
				complete = false
				break
			}
		}
		if complete {
			return index, i
		}
	}
	return nil, -1
}

func sheetCell(row []string, index int) string {
	if index < 0 || index >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[index])
}

func mappedCell(row []string, index map[string]int, key string) string {
	col, ok := index[key]
	if !ok {
		return ""
	}
	return sheetCell(row, col)
}

func parseSequenceLabel(label string) (int, float64, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return 0, 0, fmt.Errorf("empty sequence")
	}
	parts := strings.Split(strings.ReplaceAll(label, "-", "."), ".")
	if len(parts) == 0 || len(parts) > 4 {
		return 0, 0, fmt.Errorf("invalid sequence")
	}
	numbers := make([]int, len(parts))
	for i, part := range parts {
		value, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || value < 1 || value > 999 {
			return 0, 0, fmt.Errorf("invalid sequence")
		}
		numbers[i] = value
	}
	sortKey := float64(numbers[0])
	for i := 1; i < len(numbers); i++ {
		sortKey += float64(numbers[i]) / math.Pow(1000, float64(i))
	}
	return numbers[0], sortKey, nil
}

func parseProductProcessRows(rows [][]string, template importTemplateRecord) ([]productProcessImportRow, error) {
	index, headerRow := productProcessHeaderIndex(rows, template)
	if headerRow < 0 {
		return nil, httpapi.Error(400, "INVALID_HEADER", "模板列与导入文件表头不匹配")
	}
	result := []productProcessImportRow{}
	pattern := getImportPattern(template.PatternCode)
	fillDown := map[string]bool{}
	for _, key := range pattern.Behavior.FillDownFields {
		fillDown[key] = true
	}
	lastProductCode, lastShortCode, lastStyleName, lastCustomerCode, lastCustomerName := "", "", "", "", ""
	lastRawProductCode, lastRawShortCode := "", ""
	groupProductCode, groupStyle := "", ""
	for i := headerRow + 1; i < len(rows); i++ {
		row := rows[i]
		rawProductCode := mappedCell(row, index, "product_code")
		shortCode := mappedCell(row, index, "short_code")
		styleName := mappedCell(row, index, "style_name")
		rawStyleName := strings.TrimSpace(styleName)
		sequenceText := mappedCell(row, index, "sequence_no")
		processName := mappedCell(row, index, "process_name")
		priceText := mappedCell(row, index, "unit_price")
		description := mappedCell(row, index, "description")
		customerCode := mappedCell(row, index, "customer_code")
		customerName := mappedCell(row, index, "customer_name")
		rawValues := map[string]string{
			"query_code": mappedCell(row, index, "query_code"),
			"product_code": rawProductCode, "short_code": shortCode, "style_name": styleName,
			"customer_code": customerCode, "customer_name": customerName,
			"sequence_no": sequenceText, "process_name": processName,
			"unit_price": priceText, "description": description,
		}
		if rawProductCode == "" && shortCode == "" && sequenceText == "" && processName == "" && priceText == "" && customerCode == "" && customerName == "" {
			continue
		}
		skipSummary := false
		for _, text := range pattern.Behavior.SkipSummaryTexts {
			if text != "" && (processName == text || strings.HasPrefix(processName, text)) {
				skipSummary = true
				break
			}
		}
		if skipSummary {
			continue
		}
		isNewGroup := false
		if rawProductCode != "" && rawProductCode != lastRawProductCode {
			isNewGroup = true
			if pattern.Behavior.MergeVariantGroups && lastRawProductCode != "" && productVariantBase(rawProductCode) == productVariantBase(lastRawProductCode) {
				if seq, err := strconv.Atoi(strings.TrimSpace(sequenceText)); err == nil && seq > 1 {
					isNewGroup = false
				}
			}
		} else if rawProductCode == "" && shortCode != "" && shortCode != lastRawShortCode {
			isNewGroup = true
		}
		if isNewGroup {
			groupProductCode = rawProductCode
			groupStyle = ""
		}
		if groupProductCode == "" && rawProductCode != "" {
			groupProductCode = rawProductCode
		}
		productCode := rawProductCode
		if pattern.Behavior.MergeVariantGroups {
			productCode = groupProductCode
		}
		if productCode == "" && pattern.Behavior.MergeVariantGroups && lastProductCode != "" && (shortCode == "" || shortCode == lastShortCode) {
			productCode = lastProductCode
		}
		if shortCode == "" && fillDown["short_code"] {
			shortCode = lastShortCode
		}
		if productCode == "" && shortCode != "" {
			productCode = "SHORT-" + shortCode
		}
		if pattern.Behavior.StyleFromGroupHead {
			if isNewGroup && styleName != "" {
				groupStyle = strings.TrimSpace(styleName)
			}
			styleName = groupStyle
		} else if styleName == "" && fillDown["style_name"] {
			styleName = lastStyleName
		}
		if strings.TrimSpace(styleName) == "" {
			if extracted := extractStyleFromProductCode(productCode); extracted != "" {
				styleName = extracted
			} else {
				styleName = unknownStyleName(productCode, shortCode)
			}
			if pattern.Behavior.StyleFromGroupHead {
				groupStyle = styleName
			}
		}
		rawValues["style_name"] = styleName
		if customerCode == "" && fillDown["customer_code"] {
			customerCode = lastCustomerCode
		}
		if customerName == "" && fillDown["customer_name"] {
			customerName = lastCustomerName
		}
		if len(template.RequiredDataColumns) > 0 {
			filtered := false
			for _, key := range template.RequiredDataColumns {
				if _, mapped := index[key]; !mapped {
					continue
				}
				if strings.TrimSpace(rawValues[key]) == "" {
					filtered = true
					break
				}
			}
			if filtered {
				continue
			}
		}
		if priceText == "" {
			priceText = "0"
		}
		item := productProcessImportRow{
			RowNo:         i + 1,
			ProductCode:   productCode,
			ShortCode:     shortCode,
			StyleName:     styleName,
			RawStyleName:  rawStyleName,
			SequenceLabel: sequenceText,
			ProcessName:   processName,
			UnitPrice:     priceText,
			Description:   description,
			QueryCode:     mappedCell(row, index, "query_code"),
			CustomerCode:  customerCode,
			CustomerName:  customerName,
		}
		sequence, sortKey, err := parseSequenceLabel(sequenceText)
		if err != nil {
			item.Issue = "INVALID_SEQUENCE"
		} else {
			item.SequenceNo = sequence
			item.SortKey = sortKey
		}
		if item.Issue == "" && productCode == "" {
			item.Issue = "MISSING_PRODUCT"
		}
		if item.Issue == "" && processName == "" {
			item.Issue = "EMPTY_PROCESS_NAME"
		}
		if item.Issue == "" {
			price, err := decimal.NewFromString(strings.ReplaceAll(item.UnitPrice, ",", ""))
			if err != nil || price.IsNegative() {
				item.Issue = "INVALID_UNIT_PRICE"
			} else {
				item.UnitPrice = price.String()
			}
		}
		result = append(result, item)
		if productCode != "" {
			lastProductCode = productCode
		}
		if shortCode != "" {
			lastShortCode = shortCode
		}
		if styleName != "" {
			lastStyleName = styleName
		}
		if customerCode != "" {
			lastCustomerCode = customerCode
		}
		if customerName != "" {
			lastCustomerName = customerName
		}
		lastRawProductCode = rawProductCode
		lastRawShortCode = shortCode
	}
	return result, nil
}

type sequenceLevel struct {
	Key  string
	Rows []productProcessImportRow
}

type rowLayout struct {
	Level    int
	Child    int
	Parallel bool
}

func sequenceLevelKey(label string) string {
	parts := strings.Split(strings.ReplaceAll(label, "-", "."), ".")
	if len(parts) > 1 {
		return strings.Join(parts[:len(parts)-1], ".")
	}
	return parts[0]
}

func buildSequenceLevels(rows []productProcessImportRow) []sequenceLevel {
	ordered := append([]productProcessImportRow{}, rows...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].SortKey == ordered[j].SortKey {
			return ordered[i].RowNo < ordered[j].RowNo
		}
		return ordered[i].SortKey < ordered[j].SortKey
	})
	levels := []sequenceLevel{}
	byKey := map[string]int{}
	for _, row := range ordered {
		key := sequenceLevelKey(row.SequenceLabel)
		pos, ok := byKey[key]
		if !ok {
			pos = len(levels)
			byKey[key] = pos
			levels = append(levels, sequenceLevel{Key: key})
		}
		levels[pos].Rows = append(levels[pos].Rows, row)
	}
	sort.SliceStable(levels, func(i, j int) bool {
		if len(levels[i].Rows) == 0 || len(levels[j].Rows) == 0 {
			return len(levels[i].Rows) > len(levels[j].Rows)
		}
		return levels[i].Rows[0].SortKey < levels[j].Rows[0].SortKey
	})
	return levels
}

func groupProductProcessRows(rows []productProcessImportRow) []productImportGroup {
	groups := []productImportGroup{}
	byCode := map[string]int{}
	for _, row := range rows {
		if row.Issue != "" {
			continue
		}
		pos, ok := byCode[row.ProductCode]
		if !ok {
			pos = len(groups)
			byCode[row.ProductCode] = pos
			groups = append(groups, productImportGroup{
				ProductCode: row.ProductCode,
				RowNo:       row.RowNo,
			})
		}
		group := &groups[pos]
		if group.ShortCode == "" && row.ShortCode != "" {
			group.ShortCode = row.ShortCode
		}
		if row.SequenceNo == 1 && row.StyleName != "" {
			group.StyleName = row.StyleName
		} else if group.StyleName == "" && row.StyleName != "" {
			group.StyleName = row.StyleName
		}
		if row.SequenceNo == 1 && row.RawStyleName != "" {
			group.ProductName = row.RawStyleName
		} else if group.ProductName == "" && row.RawStyleName != "" {
			group.ProductName = row.RawStyleName
		}
		if group.CustomerCode == "" && row.CustomerCode != "" {
			group.CustomerCode = row.CustomerCode
		}
		if group.CustomerName == "" && row.CustomerName != "" {
			group.CustomerName = row.CustomerName
		}
		group.Rows = append(group.Rows, row)
	}
	for i := range groups {
		if strings.TrimSpace(groups[i].ProductName) == "" {
			groups[i].ProductName = unknownProductNameFor(groups[i].ProductCode, groups[i].ShortCode)
		}
	}
	return groups
}

func loadProductProcessTemplate(ctx context.Context, api *httpapi.API, tenantID, templateID string) (importTemplateRecord, error) {
	if templateID != "" {
		return loadImportTemplate(ctx, api, tenantID, templateID)
	}
	item, err := defaultImportTemplate(ctx, api, tenantID, productProcessSheetJobType)
	if err != nil {
		return defaultProductProcessTemplate(), nil
	}
	return item, nil
}

func readXlsxRows(file *os.File, sheetName string) ([][]string, error) {
	book, err := excelize.OpenReader(file)
	if err != nil {
		return nil, httpapi.Error(400, "INVALID_XLSX", "xlsx 文件无法解析")
	}
	defer book.Close()
	sheets := book.GetSheetList()
	if len(sheets) == 0 {
		return nil, httpapi.Error(400, "INVALID_XLSX", "xlsx 文件没有工作表")
	}
	selected := sheets[0]
	if sheetName != "" {
		for _, name := range sheets {
			if name == sheetName {
				selected = name
				break
			}
		}
	}
	rows, err := book.GetRows(selected)
	if err != nil {
		return nil, httpapi.Error(400, "INVALID_XLSX", "xlsx 工作表无法读取")
	}
	return rows, nil
}

func readXlsRows(file *os.File, sheetName string) ([][]string, error) {
	book, err := xls.OpenReader(file, "utf-8")
	if err != nil || book.NumSheets() == 0 {
		return nil, httpapi.Error(400, "INVALID_XLS", "xls 文件无法解析")
	}
	sheet := book.GetSheet(0)
	if sheetName != "" {
		for i := 0; i < book.NumSheets(); i++ {
			if candidate := book.GetSheet(i); candidate != nil && candidate.Name == sheetName {
				sheet = candidate
				break
			}
		}
	}
	if sheet == nil {
		return nil, httpapi.Error(400, "INVALID_XLS", "xls 文件没有工作表")
	}
	maxCol := 0
	for r := 0; r <= int(sheet.MaxRow); r++ {
		if row := sheet.Row(r); row != nil && row.LastCol() > maxCol {
			maxCol = row.LastCol()
		}
	}
	rows := make([][]string, int(sheet.MaxRow)+1)
	for r := range rows {
		rows[r] = make([]string, maxCol+1)
		row := sheet.Row(r)
		if row == nil {
			continue
		}
		for c := row.FirstCol(); c <= row.LastCol() && c <= maxCol; c++ {
			if c >= 0 {
				rows[r][c] = row.Col(c)
			}
		}
	}
	return rows, nil
}

func spreadsheetSheetNames(file *os.File, format string) ([]string, error) {
	if format == "xlsx" {
		book, err := excelize.OpenReader(file)
		if err != nil {
			return nil, httpapi.Error(400, "INVALID_XLSX", "xlsx 文件无法解析")
		}
		defer book.Close()
		names := book.GetSheetList()
		if len(names) == 0 {
			return nil, httpapi.Error(400, "INVALID_XLSX", "xlsx 文件没有工作表")
		}
		return names, nil
	}
	book, err := xls.OpenReader(file, "utf-8")
	if err != nil || book.NumSheets() == 0 {
		return nil, httpapi.Error(400, "INVALID_XLS", "xls 文件无法解析")
	}
	names := []string{}
	for i := 0; i < book.NumSheets(); i++ {
		if sheet := book.GetSheet(i); sheet != nil {
			names = append(names, sheet.Name)
		}
	}
	if len(names) == 0 {
		return nil, httpapi.Error(400, "INVALID_XLS", "xls 文件没有工作表")
	}
	return names, nil
}

func readSpreadsheetRows(ctx context.Context, api *httpapi.API, tenantID, attachmentID, sheetName string) ([][]string, []string, string, error) {
	var storageKey string
	if err := api.DBW.QueryRow(ctx, "SELECT storage_key FROM attachment WHERE tenant_id=$1 AND id=$2", tenantID, attachmentID).Scan(&storageKey); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, "", httpapi.Error(404, "NOT_FOUND", "导入文件不存在")
		}
		return nil, nil, "", err
	}
	file, err := os.Open(filepath.Join(api.Config.AttachmentDir, storageKey, "content"))
	if err != nil {
		return nil, nil, "", httpapi.Error(404, "NOT_FOUND", "导入文件内容不存在")
	}
	defer file.Close()
	format, err := detectSpreadsheetFormat(file)
	if err != nil {
		return nil, nil, "", err
	}
	if _, err := file.Seek(0, 0); err != nil {
		return nil, nil, "", err
	}
	sheets, err := spreadsheetSheetNames(file, format)
	if err != nil {
		return nil, nil, "", err
	}
	selected := sheetName
	if selected == "" {
		selected = sheets[0]
	} else {
		found := false
		for _, name := range sheets {
			if name == selected {
				found = true
				break
			}
		}
		if !found {
			selected = sheets[0]
		}
	}
	if _, err := file.Seek(0, 0); err != nil {
		return nil, nil, "", err
	}
	var rows [][]string
	if format == "xlsx" {
		rows, err = readXlsxRows(file, selected)
	} else {
		rows, err = readXlsRows(file, selected)
	}
	return rows, sheets, selected, err
}

func detectSpreadsheetFormat(file *os.File) (string, error) {
	header := make([]byte, 8)
	n, err := file.ReadAt(header, 0)
	if err != nil && n == 0 {
		return "", httpapi.Error(400, "INVALID_FILE", "文件无法读取")
	}
	if bytes.HasPrefix(header[:n], []byte("PK\x03\x04")) {
		return "xlsx", nil
	}
	if bytes.HasPrefix(header[:n], []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}) {
		return "xls", nil
	}
	return "", httpapi.Error(400, "INVALID_FILE", "仅支持 xls 或 xlsx 文件")
}

func readProductProcessRows(ctx context.Context, api *httpapi.API, tenantID, attachmentID, templateID string) ([]productProcessImportRow, error) {
	template, err := loadProductProcessTemplate(ctx, api, tenantID, templateID)
	if err != nil {
		return nil, err
	}
	rows, _, _, err := readSpreadsheetRows(ctx, api, tenantID, attachmentID, template.SheetName)
	if err != nil {
		return nil, err
	}
	return parseProductProcessRows(rows, template)
}

func decodeProductImportOptions(raw json.RawMessage) (productImportOptions, error) {
	var options productImportOptions
	if len(raw) == 0 {
		return options, nil
	}
	if err := json.Unmarshal(raw, &options); err != nil {
		return options, httpapi.Error(400, "VALIDATION_ERROR", "导入参数格式错误")
	}
	options.CustomerCode = strings.TrimSpace(options.CustomerCode)
	options.CustomerName = strings.TrimSpace(options.CustomerName)
	options.TemplateID = strings.TrimSpace(options.TemplateID)
	options.FileFormat = strings.ToLower(strings.TrimSpace(options.FileFormat))
	return options, nil
}

func resolveProductImportCustomer(ctx context.Context, api *httpapi.API, tenantID string, options productImportOptions) (*string, error) {
	if options.CustomerCode == "" && options.CustomerName == "" {
		return nil, nil
	}
	var id string
	if options.CustomerCode != "" {
		err := api.DBW.QueryRow(ctx, "SELECT id FROM customer WHERE tenant_id=$1 AND code=$2", tenantID, options.CustomerCode).Scan(&id)
		if err == nil {
			return &id, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	if options.CustomerName != "" {
		err := api.DBW.QueryRow(ctx, "SELECT id FROM customer WHERE tenant_id=$1 AND lower(btrim(name))=lower(btrim($2)) ORDER BY id LIMIT 1", tenantID, options.CustomerName).Scan(&id)
		if err == nil {
			return &id, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	return nil, httpapi.Error(404, "CUSTOMER_NOT_FOUND", "客户编码或名称不存在")
}

func ensureProductImportCustomer(ctx context.Context, api *httpapi.API, p auth.Principal, options productImportOptions, sharedVirtualCustomerID *string, virtualSeed string) (*string, error) {
	if id, err := resolveProductImportCustomer(ctx, api, p.TenantID, options); err == nil && id != nil {
		return id, nil
	} else if err != nil {
		var appErr *httpapi.AppError
		if !errors.As(err, &appErr) || appErr.Code != "CUSTOMER_NOT_FOUND" {
			return nil, err
		}
	}
	if sharedVirtualCustomerID != nil && *sharedVirtualCustomerID != "" {
		return sharedVirtualCustomerID, nil
	}
	code, name := virtualCustomerIdentity(virtualSeed)
	var existingID string
	if err := api.DBW.QueryRow(ctx, "SELECT id FROM customer WHERE tenant_id=$1 AND code=$2", p.TenantID, code).Scan(&existingID); err == nil {
		if sharedVirtualCustomerID != nil {
			*sharedVirtualCustomerID = existingID
			return sharedVirtualCustomerID, nil
		}
		return &existingID, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	customerID, now := platform.ID(), platform.Now()
	if _, err := api.DBW.Exec(ctx, `INSERT INTO customer(tenant_id,id,code,name,status,created_at,created_by,created_node,updated_at,updated_by,updated_node,version)
		VALUES($1,$2,$3,$4,'active',$5,$6,$7,$5,$6,$7,1)`, p.TenantID, customerID, code, name, now, p.UserID, api.Config.NodeID); err != nil {
		return nil, err
	}
	if sharedVirtualCustomerID != nil {
		*sharedVirtualCustomerID = customerID
		return sharedVirtualCustomerID, nil
	}
	return &customerID, nil
}

func unknownProductName() string {
	return fmt.Sprintf("未知产品-%s", strings.ToUpper(platform.ID()[:10]))
}

func unknownProductNameFor(productCode, shortCode string) string {
	seed := strings.TrimSpace(productCode)
	if seed == "" {
		seed = strings.TrimSpace(shortCode)
	}
	if seed == "" {
		seed = platform.ID()
	}
	sum := sha1.Sum([]byte("product-import-product:" + seed))
	return fmt.Sprintf("未知产品-%s", strings.ToUpper(hex.EncodeToString(sum[:])[:8]))
}

func virtualCustomerIdentity(seed string) (string, string) {
	sum := sha1.Sum([]byte("product-import-customer:" + seed))
	token := strings.ToUpper(hex.EncodeToString(sum[:])[:10])
	return "UNK" + token, "未知客户-" + token
}

var (
	cjkStylePattern = regexp.MustCompile(`[\x{4e00}-\x{9fff}]+`)
	tBeforeStylePattern = regexp.MustCompile(`(?i)T\s*$`)
)

func extractStyleFromProductCode(productCode string) string {
	matches := cjkStylePattern.FindAllString(strings.TrimSpace(productCode), -1)
	if len(matches) == 0 {
		return ""
	}
	parts := []string{}
	for _, part := range matches {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(part, "款")
		if part == "" {
			continue
		}
		if part == "恤" && tBeforeStylePattern.MatchString(strings.TrimSpace(strings.Split(productCode, part)[0])) {
			part = "T恤"
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "、")
}

func unknownStyleName(productCode, shortCode string) string {
	seed := strings.TrimSpace(productCode)
	if seed == "" {
		seed = strings.TrimSpace(shortCode)
	}
	if seed == "" {
		seed = platform.ID()
	}
	sum := sha1.Sum([]byte(seed))
	return fmt.Sprintf("未知款式-%s", strings.ToUpper(hex.EncodeToString(sum[:])[:8]))
}

func insertImportError(ctx context.Context, api *httpapi.API, tenantID, jobID string, rowNo int, field, code, message, raw string) error {
	_, err := api.DBW.Exec(ctx, `INSERT INTO import_job_error(tenant_id,id,import_job_id,row_no,field_key,error_code,message,raw_value) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		tenantID, platform.ID(), jobID, rowNo, field, code, message, truncateImportValue(raw))
	return err
}

func truncateImportValue(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 500 {
		return value[:500]
	}
	return value
}

func validateProductProcessRows(ctx context.Context, api *httpapi.API, tenantID, jobID string, rows []productProcessImportRow, options productImportOptions, writeErrors bool) (int, int, error) {
	success, failed := 0, 0
	for i := range rows {
		row := &rows[i]
		if row.Issue == "" {
			success++
			continue
		}
		failed++
		if !writeErrors {
			continue
		}
		field := "row"
		switch row.Issue {
		case "INVALID_SEQUENCE":
			field = "sequence_no"
		case "INVALID_UNIT_PRICE":
			field = "unit_price"
		case "EMPTY_PROCESS_NAME":
			field = "process_name"
		case "MISSING_PRODUCT":
			field = "product_code"
		case "CUSTOMER_NOT_FOUND":
			field = "customer"
		}
		message := productProcessIssueMessage(row.Issue)
		if err := insertImportError(ctx, api, tenantID, jobID, row.RowNo, field, row.Issue, message, fmt.Sprintf("%s/%s/%s", row.ProductCode, row.ProcessName, row.UnitPrice)); err != nil {
			return 0, 0, err
		}
	}
	return success, failed, nil
}

func productProcessIssueMessage(issue string) string {
	message := map[string]string{
		"INVALID_SEQUENCE":   "工序号必须为正整数",
		"INVALID_UNIT_PRICE": "单价必须为非负数字",
		"EMPTY_PROCESS_NAME": "工序名称不能为空",
		"MISSING_PRODUCT":    "款号或款号简称至少提供一项",
		"CUSTOMER_NOT_FOUND": "客户编码或名称不存在",
	}[issue]
	if message == "" {
		return issue
	}
	return message
}

func validateProductProcessImport(ctx context.Context, api *httpapi.API, tenantID, attachmentID, jobID string, options productImportOptions) (int, int, int, error) {
	rows, err := readProductProcessRows(ctx, api, tenantID, attachmentID, options.TemplateID)
	if err != nil {
		return 0, 0, 0, err
	}
	if _, err = api.DBW.Exec(ctx, "DELETE FROM import_job_error WHERE tenant_id=$1 AND import_job_id=$2", tenantID, jobID); err != nil {
		return 0, 0, 0, err
	}
	success, failed, err := validateProductProcessRows(ctx, api, tenantID, jobID, rows, options, true)
	if err != nil {
		return 0, 0, 0, err
	}
	return len(rows), success, failed, nil
}

func insertImportLog(ctx context.Context, tx pgx.Tx, tenantID, jobID string, rowNo int, entityType, entityID, action, sourceValue, finalValue, message string) error {
	_, err := tx.Exec(ctx, `INSERT INTO import_job_log(tenant_id,id,import_job_id,row_no,entity_type,entity_id,action,source_value,final_value,message,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		tenantID, platform.ID(), jobID, rowNo, entityType, entityID, action, truncateImportValue(sourceValue), truncateImportValue(finalValue), truncateImportValue(message), platform.Now())
	return err
}

func nextAvailableCode(base string, used map[string]bool) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(base))
	if !used[key] {
		used[key] = true
		return base, false
	}
	for version := 1; version <= 999; version++ {
		candidate := fmt.Sprintf("%s-v%d", base, version)
		key = strings.ToLower(strings.TrimSpace(candidate))
		if !used[key] {
			used[key] = true
			return candidate, true
		}
	}
	return "", false
}

func processNameKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func processNameHash(name string) string {
	sum := sha1.Sum([]byte(processNameKey(name)))
	return hex.EncodeToString(sum[:])
}

func ensureImportedProcess(ctx context.Context, tx pgx.Tx, api *httpapi.API, p auth.Principal, processByKey map[string]string, name, price, instruction string) (string, bool, error) {
	key := processNameKey(name)
	if id, ok := processByKey[key]; ok {
		return id, false, nil
	}
	sourceKey := processNameHash(name)
	code, err := nextImportProcessCode(ctx, tx, p.TenantID)
	if err != nil {
		return "", false, err
	}
	id, now := platform.ID(), platform.Now()
	_, err = tx.Exec(ctx, `INSERT INTO process_definition(tenant_id,id,process_code,name,normalized_name,default_unit_price,default_report_ratio,standard_work_seconds,defect_config,work_instruction,remark,status,source_type,source_key,created_at,created_by,created_node,updated_at,updated_by,updated_node)
		VALUES($1,$2,$3,$4,$5,$6,1,0,'[]',$7,$8,'active','xlsx_import',$9,$10,$11,$12,$10,$11,$12)`,
		p.TenantID, id, code, strings.TrimSpace(name), key, price, nullableString(instruction), "产品工序表导入", sourceKey, now, p.UserID, api.Config.NodeID)
	if err != nil {
		return "", false, err
	}
	processByKey[key] = id
	return id, true, nil
}

/* nextImportProcessCode 导入自动建工序的编号：IMP-{10位纯数字流水}（如 IMP-0000000031），
 * 取代旧的 IMP-{12位Hex}。只统计纯数字后缀编号，历史 Hex 编号不参与流水；
 * 事务内查询可见本事务已插入的编号，同一次导入内流水连续。 */
func nextImportProcessCode(ctx context.Context, tx pgx.Tx, tenantID string) (string, error) {
	var maxSeq int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX((regexp_match(process_code,'^IMP-([0-9]{1,10})$'))[1]::bigint),0) FROM process_definition WHERE tenant_id=$1`, tenantID).Scan(&maxSeq); err != nil {
		return "", err
	}
	for next := maxSeq + 1; next <= 9999999999; next++ {
		code := fmt.Sprintf("IMP-%010d", next)
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM process_definition WHERE tenant_id=$1 AND process_code=$2)", tenantID, code).Scan(&exists); err != nil {
			return "", err
		}
		if !exists {
			return code, nil
		}
	}
	return "", httpapi.Error(409, "PROCESS_CODE_EXHAUSTED", "导入工序编号流水已用尽")
}

func nullableString(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return value
}

func commitProductProcessImport(ctx context.Context, api *httpapi.API, p auth.Principal, jobID, source string, options productImportOptions) (int, error) {
	rows, err := readProductProcessRows(ctx, api, p.TenantID, source, options.TemplateID)
	if err != nil {
		return 0, err
	}
	if _, err := api.DBW.Exec(ctx, "DELETE FROM import_job_error WHERE tenant_id=$1 AND import_job_id=$2", p.TenantID, jobID); err != nil {
		return 0, err
	}
	success, failed, err := validateProductProcessRows(ctx, api, p.TenantID, jobID, rows, options, true)
	if err != nil {
		return 0, err
	}
	groups := groupProductProcessRows(rows)
	tx, err := api.DBW.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	codeRows, err := tx.Query(ctx, "SELECT lower(btrim(product_code)), lower(btrim(name)) FROM product WHERE tenant_id=$1", p.TenantID)
	if err != nil {
		return 0, err
	}
	usedCodes, usedNames := map[string]bool{}, map[string]bool{}
	for codeRows.Next() {
		var code, name string
		if err := codeRows.Scan(&code, &name); err != nil {
			codeRows.Close()
			return 0, err
		}
		usedCodes[code] = true
		usedNames[name] = true
	}
	codeRows.Close()

	processRows, err := tx.Query(ctx, "SELECT id, COALESCE(NULLIF(btrim(normalized_name),''), lower(btrim(name))) FROM process_definition WHERE tenant_id=$1", p.TenantID)
	if err != nil {
		return 0, err
	}
	processByKey := map[string]string{}
	for processRows.Next() {
		var id, key string
		if err := processRows.Scan(&id, &key); err != nil {
			processRows.Close()
			return 0, err
		}
		if _, exists := processByKey[key]; !exists {
			processByKey[key] = id
		}
	}
	processRows.Close()

	inserted := 0
	now := platform.Now()
	var sharedVirtualCustomerID string
	for _, group := range groups {
		baseCode := group.ProductCode
		baseName := group.ProductName
		if baseName == "" {
			baseName = unknownProductName()
		}
		finalCode, codeRenamed := nextAvailableCode(baseCode, usedCodes)
		finalName, nameRenamed := nextAvailableCode(baseName, usedNames)
		if finalCode == "" || finalName == "" {
			return 0, httpapi.Error(409, "VERSION_LIMIT", "租户内同名产品超过 999 个版本，无法继续导入")
		}
		notes := []string{fmt.Sprintf("导入任务 %s 第%d行；原款号 %s；原款式 %s", jobID, group.RowNo, baseCode, baseName)}
		if codeRenamed {
			notes = append(notes, "款号重复，系统生成 "+finalCode)
		}
		if nameRenamed {
			notes = append(notes, "产品名称重复，系统生成 "+finalName)
		}
		if codeRenamed || nameRenamed {
			notes = append(notes, "版本号由系统生成，范围 1-999")
		}
		remark := strings.Join(notes, "；")
		groupOptions := options
		if group.CustomerCode != "" || group.CustomerName != "" {
			groupOptions.CustomerCode = group.CustomerCode
			groupOptions.CustomerName = group.CustomerName
		}
		customerID, err := ensureProductImportCustomer(ctx, api, p, groupOptions, &sharedVirtualCustomerID, jobID)
		if err != nil {
			return 0, err
		}
		productID := platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO product(tenant_id,id,product_code,name,short_code,unit,customer_id,remark,status,source_import_job_id,source_row_no,created_at,created_by,created_node,updated_at,updated_by,updated_node)
			VALUES($1,$2,$3,$4,$5,'件',$6,$7,'active',$8,$9,$10,$11,$12,$10,$11,$12)`,
			p.TenantID, productID, finalCode, finalName, nullableString(group.ShortCode), customerID, remark, jobID, group.RowNo, now, p.UserID, api.Config.NodeID)
		if err != nil {
			return 0, err
		}
		if err := insertImportLog(ctx, tx, p.TenantID, jobID, group.RowNo, "product", productID, "product_created", baseCode, finalCode, remark); err != nil {
			return 0, err
		}
		levels := buildSequenceLevels(group.Rows)
		layouts := map[int]rowLayout{}
		for levelIndex, level := range levels {
			for childIndex, row := range level.Rows {
				layouts[row.RowNo] = rowLayout{Level: levelIndex, Child: childIndex, Parallel: len(level.Rows) > 1}
			}
		}
		ppIDByNode := map[string]string{}
		nodeKeyByRowNo := map[int]string{}
		for _, row := range group.Rows {
			processID, created, err := ensureImportedProcess(ctx, tx, api, p, processByKey, row.ProcessName, row.UnitPrice, row.Description)
			if err != nil {
				return 0, err
			}
			if err := insertImportLog(ctx, tx, p.TenantID, jobID, row.RowNo, "process", processID, map[bool]string{true: "process_created", false: "process_reused"}[created], row.ProcessName, row.ProcessName, "按标准化工序名称复用或新建工序定义"); err != nil {
				return 0, err
			}
			nodeKey := platform.ID()
			ppID := platform.ID()
			layout := layouts[row.RowNo]
			nodeX := 60 + layout.Level*300
			nodeY := 60 + layout.Child*150
			_, err = tx.Exec(ctx, `INSERT INTO product_process(tenant_id,id,product_id,product_version,process_id,sequence_no,sequence_label,sort_key,unit_price,report_ratio,standard_work_seconds,is_parallel,is_critical,is_required,defect_config,remark,work_instruction,created_by,node_key,source_row_no,source_query_code,node_x,node_y)
				VALUES($1,$2,$3,1,$4,$5,$13,$14,$6,1,0,$17,FALSE,TRUE,'[]',$7,$8,$9,$10,$11,$12,$15,$16)`,
				p.TenantID, ppID, productID, processID, row.SequenceNo, row.UnitPrice, "产品工序表导入行 "+strconv.Itoa(row.RowNo), nullableString(row.Description), p.UserID, nodeKey, row.RowNo, nullableString(row.QueryCode), row.SequenceLabel, row.SortKey, nodeX, nodeY, layout.Parallel)
			if err != nil {
				return 0, fmt.Errorf("写入产品工序失败(产品=%s 款号=%s 行=%d 工序号=%s 工序=%s): %w", finalCode, baseCode, row.RowNo, row.SequenceLabel, row.ProcessName, err)
			}
			ppIDByNode[nodeKey] = ppID
			nodeKeyByRowNo[row.RowNo] = nodeKey
			inserted++
			if err := insertImportLog(ctx, tx, p.TenantID, jobID, row.RowNo, "product_process", nodeKey, "route_created", fmt.Sprintf("工序号%s/%s", row.SequenceLabel, row.ProcessName), finalCode, "已写入产品工序路线"); err != nil {
				return 0, err
			}
		}
		edgeCount := 0
		for i := 0; i+1 < len(levels); i++ {
			for _, fromRow := range levels[i].Rows {
				fromID := ppIDByNode[nodeKeyByRowNo[fromRow.RowNo]]
				for _, toRow := range levels[i+1].Rows {
					toID := ppIDByNode[nodeKeyByRowNo[toRow.RowNo]]
					if fromID == "" || toID == "" {
						continue
					}
					if _, err := tx.Exec(ctx, `INSERT INTO product_process_edge(tenant_id,id,product_id,product_version,from_id,to_id,created_at)
						VALUES($1,$2,$3,1,$4,$5,$6) ON CONFLICT DO NOTHING`, p.TenantID, platform.ID(), productID, fromID, toID, now); err != nil {
						return 0, err
					}
					edgeCount++
				}
			}
		}
		if edgeCount > 0 {
			if err := insertImportLog(ctx, tx, p.TenantID, jobID, group.RowNo, "product_process_edge", productID, "edges_created", fmt.Sprintf("%d 个层级组", len(levels)), strconv.Itoa(edgeCount), "按同层并行、跨层串联规则生成拓扑边"); err != nil {
				return 0, err
			}
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE import_job SET status='committed',total_rows=$1,success_rows=$2,error_rows=$3,updated_at=$4 WHERE tenant_id=$5 AND id=$6", len(rows), success, failed, now, p.TenantID, jobID); err != nil {
		return 0, err
	}
	if err := httpapi.Audit(ctx, tx, p, api.Config.NodeID, "import_commit_product_process", "import_job", jobID, nil, map[string]any{"inserted": inserted}, ""); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return inserted, nil
}

func writeProductProcessTemplate(w http.ResponseWriter) error {
	book := excelize.NewFile()
	defer book.Close()
	sheet := book.GetSheetName(0)
	book.SetSheetName(sheet, "工序表")
	header := []string{"查询码", "款号", "款号简称", "款式", "工序号", "工序名称", "单价", "工序描述"}
	sample := []string{"F001-1-", "DEMO001", "F001", "示例款式", "1", "四线合整件", "0.8", "示例工序描述"}
	if err := book.SetSheetRow("工序表", "A1", &header); err != nil {
		return err
	}
	if err := book.SetSheetRow("工序表", "A2", &sample); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", "attachment; filename=product-process-template.xlsx")
	return book.Write(w)
}

func loadImportJobDetails(ctx context.Context, api *httpapi.API, tenantID, jobID, jobType, source string, optionsRaw json.RawMessage) (map[string]any, error) {
	errorRows, err := api.DBW.Query(ctx, `SELECT row_no,COALESCE(field_key,''),error_code,message,COALESCE(raw_value,'') FROM import_job_error WHERE tenant_id=$1 AND import_job_id=$2 ORDER BY row_no,id`, tenantID, jobID)
	if err != nil {
		return nil, err
	}
	failed := []map[string]any{}
	failedByRow := map[int]bool{}
	for errorRows.Next() {
		var rowNo int
		var field, code, message, raw string
		if err := errorRows.Scan(&rowNo, &field, &code, &message, &raw); err != nil {
			errorRows.Close()
			return nil, err
		}
		failedByRow[rowNo] = true
		failed = append(failed, map[string]any{"row_no": rowNo, "field": field, "error_code": code, "message": message, "raw_value": raw})
	}
	errorRows.Close()

	success := []map[string]any{}
	if jobType == productProcessSheetJobType {
		options, err := decodeProductImportOptions(optionsRaw)
		if err != nil {
			return nil, err
		}
		rows, err := readProductProcessRows(ctx, api, tenantID, source, options.TemplateID)
		if err != nil {
			return nil, err
		}
		if _, _, err := validateProductProcessRows(ctx, api, tenantID, jobID, rows, options, false); err != nil {
			return nil, err
		}
		groups := groupProductProcessRows(rows)
		productNameByCode := map[string]string{}
		customerByCode := map[string]string{}
		optionsCustomer := strings.TrimSpace(options.CustomerCode + " " + options.CustomerName)
		_, virtualCustomerName := virtualCustomerIdentity(jobID)
		for _, group := range groups {
			productNameByCode[group.ProductCode] = group.ProductName
			customer := strings.TrimSpace(group.CustomerCode + " " + group.CustomerName)
			if customer == "" {
				customer = optionsCustomer
			}
			if customer == "" {
				customer = virtualCustomerName
			}
			customerByCode[group.ProductCode] = customer
		}
		for _, row := range rows {
			if row.Issue != "" || failedByRow[row.RowNo] {
				continue
			}
			productName := productNameByCode[row.ProductCode]
			if strings.TrimSpace(productName) == "" {
				productName = unknownProductNameFor(row.ProductCode, row.ShortCode)
			}
			customer := customerByCode[row.ProductCode]
			if customer == "" {
				customer = virtualCustomerName
			}
			success = append(success, map[string]any{
				"row_no":       row.RowNo,
				"product_name": productName,
				"product_code": row.ProductCode,
				"short_code":   row.ShortCode,
				"style_name":   row.StyleName,
				"sequence_no":  row.SequenceLabel,
				"process_name": row.ProcessName,
				"unit_price":   row.UnitPrice,
				"report_ratio": "1",
				"description":  row.Description,
				"customer":     customer,
			})
		}
		return map[string]any{"success": success, "failed": failed}, nil
	}
	rows, err := readEmployeeImport(ctx, api, tenantID, source)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		rowNo := i + 2
		if failedByRow[rowNo] || strings.TrimSpace(row.EmployeeNo) == "" || strings.TrimSpace(row.Name) == "" {
			continue
		}
		success = append(success, map[string]any{
			"row_no": rowNo, "employee_no": row.EmployeeNo, "name": row.Name,
			"position": row.Position, "workshop": row.Workshop, "line": row.Line,
		})
	}
	return map[string]any{"success": success, "failed": failed}, nil
}
