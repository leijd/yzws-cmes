package plainbackup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"clothp/internal/datastore"
	"clothp/internal/dualwrite"
	"clothp/internal/platform"
	"clothp/internal/seccrypto"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const restoreBatchSize = 200

/* RestoreTenant 把一个租户自己的明文备份包恢复到双库：
 * - 来源目录必须已通过登录态租户校验（调用方传 tenantID，内部再次核对 manifest）；
 * - 明文库写原始明文，密文库经 RowCrypto 重新加密敏感列，通过双写事务保持一致；
 * - 附件按 attachment 表记录的 storage_key 逐文件恢复原始明文字节，不按目录整体覆盖。
 * jobID 为租户恢复任务 ID，用于回写执行结果。 */
func RestoreTenant(ctx context.Context, store *datastore.Store, crypto *seccrypto.Service, writer *dualwrite.Writer,
	attachmentDir, dir, tenantID, requestedBy, jobID string) (summary map[string]any, err error) {
	defer func() {
		if err != nil {
			updateRestoreJob(ctx, store, tenantID, jobID, "failed", nil, err.Error())
		}
	}()

	var m manifest
	body, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("manifest 解析失败: %w", err)
	}
	if m.TenantID != tenantID {
		return nil, fmt.Errorf("备份包属于其他租户，拒绝恢复")
	}
	if m.FormatVersion != "" && m.FormatVersion != FormatVersion {
		return nil, fmt.Errorf("不支持的备份格式: %s", m.FormatVersion)
	}
	verify, err := VerifyDir(ctx, dir)
	if err != nil {
		return nil, err
	}
	if !verify.OK {
		return nil, fmt.Errorf("备份包校验失败: %v", verify.Mismatch)
	}

	var plainTx, secureTx pgx.Tx
	var dwTx *dualwrite.Tx
	if writer != nil {
		dwTx, err = writer.Begin(ctx, tenantID)
		if err != nil {
			return nil, fmt.Errorf("开启双写事务失败: %w", err)
		}
		defer dwTx.Rollback(ctx)
		plainTx, secureTx = dwTx.Plain(), dwTx.Secure()
	} else {
		plainTx, err = store.Plain.Begin(ctx)
		if err != nil {
			return nil, err
		}
		defer plainTx.Rollback(ctx)
	}

	metaDB := querier(store.Plain)
	if secureTx != nil {
		metaDB = store.Secure
	}
	ordered := orderTablesByFK(ctx, metaDB, manifestTableNames(&m))
	rowCrypto := dualwrite.NewRowCrypto(crypto)
	columnCache := map[string]map[string]bool{}
	pkCache := map[string][]string{}

	totalRows := int64(0)
	for _, table := range ordered {
		if !safeTableName.MatchString(table) {
			return nil, fmt.Errorf("非法表名: %s", table)
		}
		cols, ok := columnCache[table]
		if !ok {
			cols, err = tableColumns(ctx, metaDB, table)
			if err != nil {
				return nil, err
			}
			columnCache[table] = cols
		}
		pks, ok := pkCache[table]
		if !ok {
			pks, err = primaryKeyColumns(ctx, metaDB, table)
			if err != nil {
				return nil, err
			}
			pkCache[table] = pks
		}
		data, err := os.ReadFile(filepath.Join(dir, table+".jsonl"))
		if err != nil {
			return nil, err
		}
		plainBatch := []map[string]any{}
		secureBatch := []map[string]any{}
		flush := func() error {
			if len(plainBatch) == 0 {
				return nil
			}
			names := rowColumnNames(plainBatch, cols)
			sqlText := buildUpsertSQL(table, pks, names)
			plainJSON, _ := json.Marshal(plainBatch)
			if plainTx != nil {
				if _, e := plainTx.Exec(ctx, sqlText, string(plainJSON)); e != nil {
					return fmt.Errorf("恢复 %s 到明文库失败: %w", table, e)
				}
			}
			if secureTx != nil {
				secureJSON, _ := json.Marshal(secureBatch)
				if _, e := secureTx.Exec(ctx, sqlText, string(secureJSON)); e != nil {
					return fmt.Errorf("恢复 %s 到密文库失败: %w", table, e)
				}
			}
			totalRows += int64(len(plainBatch))
			plainBatch = plainBatch[:0]
			secureBatch = secureBatch[:0]
			return nil
		}

		scanner := bufio.NewScanner(bytes.NewReader(data))
		scanner.Buffer(make([]byte, 0, 64*1024), 32*1024*1024)
		for scanner.Scan() {
			line := scanner.Bytes()
			if len(line) == 0 {
				continue
			}
			var row map[string]any
			if err := json.Unmarshal(line, &row); err != nil {
				return nil, fmt.Errorf("%s 行解析失败: %w", table, err)
			}
			owner := ""
			if table == "tenant" {
				owner, _ = row["id"].(string)
			} else {
				owner, _ = row["tenant_id"].(string)
			}
			if owner != tenantID {
				return nil, fmt.Errorf("%s 存在非本租户数据，拒绝恢复", table)
			}
			pk := ""
			if v, ok := row["id"]; ok && v != nil {
				pk = fmt.Sprint(v)
			}
			secureRow := row
			if secureTx != nil && crypto != nil {
				secureRow, err = rowCrypto.ForSecure(ctx, tenantID, table, pk, row)
				if err != nil {
					return nil, err
				}
			}
			plainBatch = append(plainBatch, row)
			secureBatch = append(secureBatch, secureRow)
			if len(plainBatch) >= restoreBatchSize {
				if err := flush(); err != nil {
					return nil, err
				}
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
		if err := flush(); err != nil {
			return nil, err
		}
	}

	if dwTx != nil {
		if err := dwTx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("提交双写事务失败: %w", err)
		}
	} else if err := plainTx.Commit(ctx); err != nil {
		return nil, err
	}

	attachments := 0
	if m.IncludesAttachments {
		attachments, err = restoreAttachments(dir, attachmentDir, &m)
		if err != nil {
			return nil, err
		}
	}

	summary = map[string]any{
		"tenant_id": tenantID, "tables": len(ordered), "rows": totalRows,
		"attachments": attachments, "pre_backup_required": true,
	}
	updateRestoreJob(ctx, store, tenantID, jobID, "success", summary, "")
	return summary, nil
}

func manifestTableNames(m *manifest) []string {
	names := make([]string, 0, len(m.Tables))
	for _, t := range m.Tables {
		names = append(names, t.Name)
	}
	return names
}

/* orderTablesByFK 按外键依赖排序：父表先恢复，避免子表插入时违反外键。
 * 遇循环依赖则按原顺序追加剩余表，保证不丢表。 */
func orderTablesByFK(ctx context.Context, db querier, tables []string) []string {
	set := map[string]bool{}
	for _, t := range tables {
		set[t] = true
	}
	deps := map[string]map[string]bool{}
	for _, t := range tables {
		deps[t] = map[string]bool{}
	}
	rows, err := db.Query(ctx, `SELECT cl.relname,pk.relname FROM pg_constraint c
		JOIN pg_class cl ON cl.oid=c.conrelid JOIN pg_class pk ON pk.oid=c.confrelid
		JOIN pg_namespace n ON n.oid=cl.relnamespace
		WHERE c.contype='f' AND n.nspname='public'`)
	if err == nil {
		for rows.Next() {
			var child, parent string
			if rows.Scan(&child, &parent) == nil && set[child] && set[parent] && child != parent {
				deps[child][parent] = true
			}
		}
		rows.Close()
	}
	result := []string{}
	done := map[string]bool{}
	for len(result) < len(tables) {
		progress := false
		for _, t := range tables {
			if done[t] {
				continue
			}
			ready := true
			for p := range deps[t] {
				if !done[p] {
					ready = false
					break
				}
			}
			if ready {
				result = append(result, t)
				done[t] = true
				progress = true
			}
		}
		if !progress {
			for _, t := range tables {
				if !done[t] {
					result = append(result, t)
					done[t] = true
				}
			}
			break
		}
	}
	return result
}

func tableColumns(ctx context.Context, db querier, table string) (map[string]bool, error) {
	rows, err := db.Query(ctx, `SELECT column_name FROM information_schema.columns WHERE table_schema='public' AND table_name=$1`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

func primaryKeyColumns(ctx context.Context, db querier, table string) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT a.attname FROM pg_index i
		JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=ANY(i.indkey)
		WHERE i.indrelid=to_regclass(format('public.%I',$1)) AND i.indisprimary ORDER BY a.attnum`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		cols = append(cols, name)
	}
	return cols, rows.Err()
}

func rowColumnNames(rows []map[string]any, valid map[string]bool) []string {
	set := map[string]bool{}
	for _, row := range rows {
		for k := range row {
			if valid[k] {
				set[k] = true
			}
		}
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

/* buildUpsertSQL 用 jsonb_populate_record 自动适配列类型，避免手写列清单随表结构漂移。
 * 冲突时覆盖同主键行，使恢复能回滚增删改（ON CONFLICT DO NOTHING 只能补缺失行）。 */
func buildUpsertSQL(table string, pks, cols []string) string {
	quote := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
	quoted := make([]string, len(cols))
	selected := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = quote(c)
		selected[i] = "r." + quote(c)
	}
	on := "ON CONFLICT DO NOTHING"
	if len(pks) > 0 {
		keys := make([]string, len(pks))
		for i, c := range pks {
			keys[i] = quote(c)
		}
		pkSet := map[string]bool{}
		for _, c := range pks {
			pkSet[c] = true
		}
		updates := []string{}
		for _, c := range cols {
			if !pkSet[c] {
				updates = append(updates, quote(c)+"=EXCLUDED."+quote(c))
			}
		}
		if len(updates) > 0 {
			on = "ON CONFLICT (" + strings.Join(keys, ",") + ") DO UPDATE SET " + strings.Join(updates, ",")
		}
	}
	return fmt.Sprintf(`INSERT INTO %s (%s) SELECT %s FROM jsonb_array_elements($1::jsonb) AS j
		CROSS JOIN LATERAL jsonb_populate_record(NULL::%s, j) AS r %s`,
		quote(table), strings.Join(quoted, ","), strings.Join(selected, ","), quote(table), on)
}

/* restoreAttachments 从备份包恢复原始文件字节；逐项校验 SHA-256，禁止路径穿越。 */
func restoreAttachments(dir, attachmentDir string, m *manifest) (int, error) {
	if attachmentDir == "" {
		return 0, fmt.Errorf("attachment directory not configured")
	}
	data, err := os.ReadFile(filepath.Join(dir, "attachments.json"))
	if err != nil {
		return 0, err
	}
	sum := sha256.Sum256(data)
	if m.AttachmentsSHA256 != "" && hex.EncodeToString(sum[:]) != m.AttachmentsSHA256 {
		return 0, fmt.Errorf("附件清单校验失败")
	}
	var list []*attachmentManifest
	if err := json.Unmarshal(data, &list); err != nil {
		return 0, fmt.Errorf("附件清单解析失败: %w", err)
	}
	count := 0
	for _, item := range list {
		if item.StorageKey == "" || filepath.Base(item.StorageKey) != item.StorageKey || item.StorageKey == "." || item.StorageKey == ".." {
			return 0, fmt.Errorf("非法附件存储键: %s", item.StorageKey)
		}
		rel := filepath.FromSlash(item.File)
		if filepath.Base(rel) != "content" || filepath.Base(filepath.Dir(rel)) != item.StorageKey || filepath.Base(filepath.Dir(filepath.Dir(rel))) != "attachments" {
			return 0, fmt.Errorf("非法附件包内路径: %s", item.File)
		}
		content, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			return 0, err
		}
		actual := sha256.Sum256(content)
		if item.SHA256 != "" && hex.EncodeToString(actual[:]) != item.SHA256 {
			return 0, fmt.Errorf("附件 %s 内容校验失败", item.ID)
		}
		targetDir := filepath.Join(attachmentDir, item.StorageKey)
		if err := os.MkdirAll(targetDir, 0o700); err != nil {
			return 0, err
		}
		if err := os.WriteFile(filepath.Join(targetDir, "content"), content, 0o600); err != nil {
			return 0, err
		}
		count++
	}
	return count, nil
}

func updateRestoreJob(ctx context.Context, store *datastore.Store, tenantID, jobID, status string, summary map[string]any, errText string) {
	now := platform.Now()
	for _, pool := range []*pgxpool.Pool{store.Secure, store.Plain} {
		if pool == nil {
			continue
		}
		var err error
		if status == "success" {
			_, err = pool.Exec(ctx, `UPDATE tenant_restore_job SET status=$3,restored_tables=$4,restored_rows=$5,restored_attachments=$6,finished_at=$7,error=NULL WHERE tenant_id=$1 AND id=$2`,
				tenantID, jobID, status, asInt(summary["tables"]), asInt64(summary["rows"]), asInt(summary["attachments"]), now)
		} else {
			_, err = pool.Exec(ctx, `UPDATE tenant_restore_job SET status=$3,error=$4,finished_at=$5 WHERE tenant_id=$1 AND id=$2`,
				tenantID, jobID, status, errText, now)
		}
		if err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "[plainbackup] update restore job %s: %v\n", jobID, err)
		}
	}
}

func asInt(v any) int {
	if n, ok := v.(int); ok {
		return n
	}
	return 0
}

func asInt64(v any) int64 {
	if n, ok := v.(int64); ok {
		return n
	}
	return 0
}
