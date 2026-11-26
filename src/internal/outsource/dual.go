package outsource

import (
	"context"

	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"github.com/jackc/pgx/v5"
)

/* beginTx 统一双写事务入口（D-05 改造）：业务写入经 2PC 同时落 plain/secure，
 * 根除"主数据/委外单只在 secure 落库、plain 侧外键断裂"问题。 */
func beginTx(ctx context.Context, api *httpapi.API, tenantID string) (*dualwrite.Tx, error) {
	return api.Writer.Begin(ctx, tenantID)
}

/* qtx 事务内读/审计句柄：secure 优先，单库降级用 plain。 */
func qtx(tx *dualwrite.Tx) pgx.Tx {
	return dualwrite.NewPgxTx(tx)
}
