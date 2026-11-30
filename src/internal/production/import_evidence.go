package production

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"clothp/internal/platform"
	xlwt "github.com/LaoQi/xlwt-go"
	"github.com/jackc/pgx/v5"
	"github.com/xuri/excelize/v2"
)

func readAttachmentBytes(ctx context.Context, api *httpapi.API, tenantID, attachmentID string) ([]byte, error) {
	var storageKey string
	if err := api.DBW.QueryRow(ctx, "SELECT storage_key FROM attachment WHERE tenant_id=$1 AND id=$2", tenantID, attachmentID).Scan(&storageKey); err != nil {
		return nil, httpapi.Error(404, "NOT_FOUND", "导入文件不存在")
	}
	return os.ReadFile(filepath.Join(api.Config.AttachmentDir, storageKey, "content"))
}

func detectSpreadsheetFormatBytes(data []byte) string {
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		return "xlsx"
	}
	if bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}) {
		return "xls"
	}
	return ""
}

func buildEvidenceRows(rows [][]string, template importTemplateRecord, successRows, failedRows map[int]bool, frameByRowNo map[int]string) ([][]string, map[int]bool, map[int]string) {
	if len(rows) == 0 {
		return [][]string{{"导入状态"}}, map[int]bool{}, map[int]string{}
	}
	headerIndex := template.HeaderRow - 1
	if _, detected := productProcessHeaderIndex(rows, template); detected >= 0 {
		headerIndex = detected
	}
	if headerIndex < 0 || headerIndex >= len(rows) {
		headerIndex = 0
	}
	out := [][]string{append([]string{"导入状态"}, rows[headerIndex]...)}
	failedByOutput := map[int]bool{}
	frameByOutput := map[int]string{}
	for i := headerIndex + 1; i < len(rows); i++ {
		rowNo := i + 1
		status := ""
		if failedRows[rowNo] {
			status = "失败"
			failedByOutput[len(out)] = true
		} else if successRows[rowNo] {
			status = "成功"
		}
		if frame := frameByRowNo[rowNo]; frame != "" {
			frameByOutput[len(out)] = frame
		}
		out = append(out, append([]string{status}, rows[i]...))
	}
	return out, failedByOutput, frameByOutput
}

func renderImportEvidence(rows [][]string, failedByOutput map[int]bool, frameByOutput map[int]string, sheetName, format string) ([]byte, error) {
	if sheetName == "" {
		sheetName = "导入报告"
	}
	var buf bytes.Buffer
	if format == "xls" {
		book := xlwt.NewWorkbook()
		sheet, err := book.AddSheet(sheetName)
		if err != nil {
			return nil, err
		}
		failedFont := xlwt.NewFont()
		failedFont.ColourIndex = 0x0A
		failedStyle := xlwt.NewXFStyle()
		failedStyle.Font = failedFont
		blueBorder := xlwt.NewBorders()
		blueBorder.Left, blueBorder.Right, blueBorder.Top, blueBorder.Bottom = xlwt.BorderDouble, xlwt.BorderDouble, xlwt.BorderDouble, xlwt.BorderDouble
		blueBorder.LeftColour, blueBorder.RightColour, blueBorder.TopColour, blueBorder.BottomColour = 0x0C, 0x0C, 0x0C, 0x0C
		blueStyle := xlwt.NewXFStyle()
		blueStyle.Borders = blueBorder
		redBorder := xlwt.NewBorders()
		redBorder.Left, redBorder.Right, redBorder.Top, redBorder.Bottom = xlwt.BorderDouble, xlwt.BorderDouble, xlwt.BorderDouble, xlwt.BorderDouble
		redBorder.LeftColour, redBorder.RightColour, redBorder.TopColour, redBorder.BottomColour = 0x0A, 0x0A, 0x0A, 0x0A
		redStyle := xlwt.NewXFStyle()
		redStyle.Borders = redBorder
		redFontBorder := xlwt.NewXFStyle()
		redFontBorder.Font = failedFont
		redFontBorder.Borders = redBorder
		for r, row := range rows {
			for c, value := range row {
				style := (*xlwt.XFStyle)(nil)
				if r > 0 && frameByOutput[r] == "red" {
					if c == 0 && failedByOutput[r] {
						style = redFontBorder
					} else {
						style = redStyle
					}
				} else if r > 0 && frameByOutput[r] == "blue" {
					style = blueStyle
				} else if r > 0 && c == 0 && failedByOutput[r] {
					style = failedStyle
				}
				if style != nil {
					if err := sheet.WriteWithStyle(r, c, value, style); err != nil {
						return nil, err
					}
				} else if err := sheet.Write(r, c, value); err != nil {
					return nil, err
				}
			}
		}
		if err := book.Save(&buf); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	book := excelize.NewFile()
	defer book.Close()
	book.SetSheetName(book.GetSheetName(0), sheetName)
	failedStyleID, err := book.NewStyle(&excelize.Style{Font: &excelize.Font{Color: "FFFF0000"}})
	if err != nil {
		return nil, err
	}
	blueBorders := []excelize.Border{
		{Type: "left", Style: 6, Color: "FF0000FF"},
		{Type: "right", Style: 6, Color: "FF0000FF"},
		{Type: "top", Style: 6, Color: "FF0000FF"},
		{Type: "bottom", Style: 6, Color: "FF0000FF"},
	}
	blueStyleID, err := book.NewStyle(&excelize.Style{Border: blueBorders})
	if err != nil {
		return nil, err
	}
	redBorders := []excelize.Border{
		{Type: "left", Style: 6, Color: "FFFF0000"},
		{Type: "right", Style: 6, Color: "FFFF0000"},
		{Type: "top", Style: 6, Color: "FFFF0000"},
		{Type: "bottom", Style: 6, Color: "FFFF0000"},
	}
	redStyleID, err := book.NewStyle(&excelize.Style{Border: redBorders})
	if err != nil {
		return nil, err
	}
	redFontBorderStyleID, err := book.NewStyle(&excelize.Style{Font: &excelize.Font{Color: "FFFF0000"}, Border: redBorders})
	if err != nil {
		return nil, err
	}
	for r, row := range rows {
		for c, value := range row {
			cell, err := excelize.CoordinatesToCellName(c+1, r+1)
			if err != nil {
				return nil, err
			}
			if err := book.SetCellValue(sheetName, cell, value); err != nil {
				return nil, err
			}
		}
		if r > 0 {
			startCell, _ := excelize.CoordinatesToCellName(1, r+1)
			endCell, _ := excelize.CoordinatesToCellName(len(row), r+1)
			switch frameByOutput[r] {
			case "blue":
				if err := book.SetCellStyle(sheetName, startCell, endCell, blueStyleID); err != nil {
					return nil, err
				}
			case "red":
				styleID := redStyleID
				if failedByOutput[r] {
					styleID = redFontBorderStyleID
				}
				if err := book.SetCellStyle(sheetName, startCell, endCell, styleID); err != nil {
					return nil, err
				}
			default:
				if failedByOutput[r] {
					cell := fmt.Sprintf("A%d", r+1)
					if err := book.SetCellStyle(sheetName, cell, cell, failedStyleID); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	if err := book.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func buildImportEvidence(ctx context.Context, api *httpapi.API, p auth.Principal, jobID, sourceAttachmentID, templateID string) (string, error) {
	template, err := loadProductProcessTemplate(ctx, api, p.TenantID, templateID)
	if err != nil {
		return "", err
	}
	sourceBytes, err := readAttachmentBytes(ctx, api, p.TenantID, sourceAttachmentID)
	if err != nil {
		return "", err
	}
	format := detectSpreadsheetFormatBytes(sourceBytes)
	if format == "" {
		return "", httpapi.Error(400, "INVALID_FILE", "导入文件仅支持 xls 或 xlsx")
	}
	rawRows, _, _, err := readSpreadsheetRows(ctx, api, p.TenantID, sourceAttachmentID, template.SheetName)
	if err != nil {
		return "", err
	}
	failedRows := map[int]bool{}
	successRows := map[int]bool{}
	groupFirstRow := map[string]int{}
	groupHasFailed := map[string]bool{}
	rowProductCode := map[int]string{}
	if parsed, parseErr := parseProductProcessRows(rawRows, template); parseErr == nil {
		for _, row := range parsed {
			rowProductCode[row.RowNo] = row.ProductCode
			if row.Issue == "" {
				successRows[row.RowNo] = true
			} else {
				failedRows[row.RowNo] = true
			}
			if row.SequenceNo == 1 {
				if _, exists := groupFirstRow[row.ProductCode]; !exists {
					groupFirstRow[row.ProductCode] = row.RowNo
				}
			}
			if row.Issue != "" {
				groupHasFailed[row.ProductCode] = true
			}
		}
	}
	errorRows, err := api.DBW.Query(ctx, "SELECT row_no FROM import_job_error WHERE tenant_id=$1 AND import_job_id=$2", p.TenantID, jobID)
	if err != nil {
		return "", err
	}
	for errorRows.Next() {
		var rowNo int
		if err := errorRows.Scan(&rowNo); err != nil {
			errorRows.Close()
			return "", err
		}
		failedRows[rowNo] = true
		delete(successRows, rowNo)
		if code := rowProductCode[rowNo]; code != "" {
			groupHasFailed[code] = true
		}
	}
	errorRows.Close()

	frameByRowNo := map[int]string{}
	for productCode, rowNo := range groupFirstRow {
		if groupHasFailed[productCode] {
			frameByRowNo[rowNo] = "red"
		} else {
			frameByRowNo[rowNo] = "blue"
		}
	}
	evidenceRows, failedByOutput, frameByOutput := buildEvidenceRows(rawRows, template, successRows, failedRows, frameByRowNo)
	content, err := renderImportEvidence(evidenceRows, failedByOutput, frameByOutput, template.SheetName, format)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(content)
	hashText := hex.EncodeToString(hash[:])
	size := int64(len(content))
	var attachmentID string
	if err := api.DBW.QueryRow(ctx, "SELECT id FROM attachment WHERE tenant_id=$1 AND sha256=$2 AND size_bytes=$3 LIMIT 1", p.TenantID, hashText, size).Scan(&attachmentID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	existing := attachmentID != ""
	if !existing {
		attachmentID = platform.ID()
		dir := filepath.Join(api.Config.AttachmentDir, attachmentID)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(dir, "content"), content, 0600); err != nil {
			return "", err
		}
	}
	mime := "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	if format == "xls" {
		mime = "application/vnd.ms-excel"
	}
	tx, err := dwBegin(ctx, api, p.TenantID)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if !existing {
		if err := dualwrite.ExecBoth(ctx, tx, `INSERT INTO attachment(tenant_id,id,sha256,mime_type,size_bytes,storage_key,process_status,sync_status,created_by,created_node,created_at)
			VALUES($1,$2,$3,$4,$5,$2,'ready','local',$6,$7,$8)`, p.TenantID, attachmentID, hashText, mime, size, p.UserID, api.Config.NodeID, platform.Now()); err != nil {
			return "", err
		}
	}
	if err := dualwrite.ExecBoth(ctx, tx, "UPDATE import_job SET evidence_attachment_id=$1 WHERE tenant_id=$2 AND id=$3", attachmentID, p.TenantID, jobID); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return attachmentID, nil
}
