package scenario

import (
	"context"

	"clothp/internal/dualwrite"
	"clothp/internal/httpapi"
	"github.com/jackc/pgx/v5"
)

/* beginTx/qtx：D-05 统一双写改造（参照 orgapp/workshops.go 与 outsource 域）。 */
func beginTx(ctx context.Context, api *httpapi.API, tenantID string) (*dualwrite.Tx, error) {
	return api.Writer.Begin(ctx, tenantID)
}

func qtx(tx *dualwrite.Tx) pgx.Tx {
	return dualwrite.NewPgxTx(tx)
}
