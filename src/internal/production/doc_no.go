package production

import (
	"context"
	"fmt"
	"time"

	"clothp/internal/dualwrite"
	"github.com/jackc/pgx/v5"
)

/* 业务单号按天流水：{前缀}-{yyyyMMdd}-{4位流水}（如 RKD-20261203-0001、CKD-20261203-0001）。
 * 取号在事务内用 advisory 锁按 租户+前缀+日期 串行化，读取现有最大流水 +1，
 * 保证单号不重复且当天流水连续；作废/冲销的单据仍占用原流水号，不回填。 */

func dailyDocNoQuery(prefix, table, column, day string, width int) string {
	pattern := fmt.Sprintf(`^%s-%s-([0-9]{%d})$`, prefix, day, width)
	return fmt.Sprintf(`SELECT COALESCE(MAX((regexp_match(%s,'%s'))[1]::bigint),0) FROM %s WHERE tenant_id=$1 AND %s ~ '%s'`, column, pattern, table, column, pattern)
}

func dailyDocNoLockKey(prefix, tenantID, day string) string {
	return fmt.Sprintf("docno:%s:%s:%s", prefix, tenantID, day)
}

/* nextDailyDocNoDual 双写事务内取号（默认 4 位流水）。 */
func nextDailyDocNoDual(ctx context.Context, tx *dualwrite.Tx, tenantID, prefix, table, column, day string) (string, error) {
	return nextDailyDocNoDualWidth(ctx, tx, tenantID, prefix, table, column, day, 4)
}

/* nextDailyDocNoDualWidth 双写事务内取号：两库都加 advisory 锁，流水取两库最大值 +1，可指定流水位数。 */
func nextDailyDocNoDualWidth(ctx context.Context, tx *dualwrite.Tx, tenantID, prefix, table, column, day string, width int) (string, error) {
	if err := dualwrite.ExecBoth(ctx, tx, "SELECT pg_advisory_xact_lock(hashtext($1))", dailyDocNoLockKey(prefix, tenantID, day)); err != nil {
		return "", err
	}
	query := dailyDocNoQuery(prefix, table, column, day, width)
	maxSeq := int64(0)
	for _, handle := range []pgx.Tx{tx.Plain(), tx.Secure()} {
		if handle == nil {
			continue
		}
		var seq int64
		if err := handle.QueryRow(ctx, query, tenantID).Scan(&seq); err != nil {
			return "", err
		}
		if seq > maxSeq {
			maxSeq = seq
		}
	}
	return fmt.Sprintf("%s-%s-%0*d", prefix, day, width, maxSeq+1), nil
}

/* nextDailyDocNoPgx 普通（DBW 双写代理）事务内取号（默认 4 位流水）。 */
func nextDailyDocNoPgx(ctx context.Context, tx pgx.Tx, tenantID, prefix, table, column, day string) (string, error) {
	return nextDailyDocNoPgxWidth(ctx, tx, tenantID, prefix, table, column, day, 4)
}

/* nextDailyDocNoPgxWidth 普通事务内取号，可指定流水位数。 */
func nextDailyDocNoPgxWidth(ctx context.Context, tx pgx.Tx, tenantID, prefix, table, column, day string, width int) (string, error) {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", dailyDocNoLockKey(prefix, tenantID, day)); err != nil {
		return "", err
	}
	var maxSeq int64
	if err := tx.QueryRow(ctx, dailyDocNoQuery(prefix, table, column, day, width), tenantID).Scan(&maxSeq); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%s-%0*d", prefix, day, width, maxSeq+1), nil
}

/* docDay 单据日期（微秒时间戳）转 yyyyMMdd；空值取当天（本地时区，与项目编号取号口径一致）。 */
func docDay(micros int64) string {
	if micros <= 0 {
		return time.Now().Format("20060102")
	}
	return time.UnixMicro(micros).Format("20060102")
}
