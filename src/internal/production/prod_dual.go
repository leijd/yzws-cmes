package production

import (
	"context"
	"net/http"

	"clothp/internal/auth"
	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"github.com/jackc/pgx/v5"
)

/* dwBegin/dwQ：D-05 统一双写改造的 production 域公共助手（参照 orgapp/workshops.go）。
 * 写语句一律 dualwrite.ExecBoth/ExecBothResult；事务内读与审计走 dwQ（secure 优先）。 */
func dwBegin(ctx context.Context, api *httpapi.API, tenantID string) (*dualwrite.Tx, error) {
	return api.Writer.Begin(ctx, tenantID)
}

func dwQ(tx *dualwrite.Tx) pgx.Tx {
	return dualwrite.NewPgxTx(tx)
}

/* dwExecOne 单语句双写：BEGIN → ExecBothResult → COMMIT（2PC）；供无多步事务的
 * 简单写端点使用；返回主写库 RowsAffected。 */
func dwExecOne(r *http.Request, api *httpapi.API, p auth.Principal, sql string, args ...any) (int64, error) {
	ctx := r.Context()
	if api.Writer != nil && api.Store != nil && api.Store.Plain != nil && api.Store.Secure != nil {
		tx, err := dwBegin(ctx, api, p.TenantID)
		if err != nil {
			return 0, err
		}
		defer tx.Rollback(ctx)
		n, err := dualwrite.ExecBothResult(ctx, tx, sql, args...)
		if err != nil {
			return 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return n, nil
	}
	res, err := api.DBW.Exec(ctx, sql, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected(), nil
}
