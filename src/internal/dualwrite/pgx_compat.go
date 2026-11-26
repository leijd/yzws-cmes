package dualwrite

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

/* PgxDB 在保留 pgxpool 读能力的同时，把 Exec/Begin 强制收敛到统一双写入口。
 * 业务代码写库只应拿到 *PgxDB，读库仍可使用原有 *pgxpool.Pool。 */
type PgxDB struct {
	*pgxpool.Pool
	writer *Writer
}

func NewPgxDB(pool *pgxpool.Pool, writer *Writer) *PgxDB {
	return &PgxDB{Pool: pool, writer: writer}
}

func (d *PgxDB) SetWriter(writer *Writer) { d.writer = writer }

func (d *PgxDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if d.writer == nil {
		return d.Pool.Exec(ctx, sql, args...)
	}
	tx, err := d.writer.Begin(ctx, "")
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	defer tx.Rollback(ctx)
	n, err := ExecBothResult(ctx, tx, sql, args...)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return pgconn.CommandTag{}, err
	}
	return commandTag(n), nil
}

func (d *PgxDB) Begin(ctx context.Context) (pgx.Tx, error) {
	if d.writer == nil {
		return d.Pool.Begin(ctx)
	}
	tx, err := d.writer.Begin(ctx, "")
	if err != nil {
		return nil, err
	}
	return NewPgxTx(tx), nil
}

func commandTag(rows int64) pgconn.CommandTag {
	return pgconn.NewCommandTag("UPDATE " + strconv.FormatInt(rows, 10))
}

/* PgxTx 让旧代码中的 tx.Exec 自动走双写；读操作走 secure 优先句柄。 */
type PgxTx struct {
	dual *Tx
}

func NewPgxTx(tx *Tx) *PgxTx { return &PgxTx{dual: tx} }

func (t *PgxTx) read() pgx.Tx {
	if t.dual.Secure() != nil {
		return t.dual.Secure()
	}
	return t.dual.Plain()
}

func (t *PgxTx) Begin(context.Context) (pgx.Tx, error) {
	return nil, errors.New("nested transactions are not supported by dualwrite.PgxTx")
}

func (t *PgxTx) Commit(ctx context.Context) error   { return t.dual.Commit(ctx) }
func (t *PgxTx) Rollback(ctx context.Context) error { return t.dual.Rollback(ctx) }

func (t *PgxTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	n, err := ExecBothResult(ctx, t.dual, sql, args...)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return commandTag(n), nil
}

func (t *PgxTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return t.read().Query(ctx, sql, args...)
}

func (t *PgxTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return t.read().QueryRow(ctx, sql, args...)
}

func (t *PgxTx) Prepare(ctx context.Context, name, sql string) (*pgconn.StatementDescription, error) {
	return t.read().Prepare(ctx, name, sql)
}

func (t *PgxTx) Conn() *pgx.Conn { return t.read().Conn() }

func (t *PgxTx) LargeObjects() pgx.LargeObjects { return t.read().LargeObjects() }

func (t *PgxTx) CopyFrom(context.Context, pgx.Identifier, []string, pgx.CopyFromSource) (int64, error) {
	return 0, errors.New("CopyFrom is not allowed: use dualwrite.ExecBoth")
}

func (t *PgxTx) SendBatch(context.Context, *pgx.Batch) pgx.BatchResults { return errorBatchResults{} }

type errorBatchResults struct{}

var errBatchForbidden = errors.New("SendBatch is not allowed: use dualwrite.ExecBoth")

func (errorBatchResults) Exec() (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errBatchForbidden
}
func (errorBatchResults) Query() (pgx.Rows, error) { return nil, errBatchForbidden }
func (errorBatchResults) QueryRow() pgx.Row        { return errorRow{err: errBatchForbidden} }
func (errorBatchResults) Close() error             { return nil }

type errorRow struct{ err error }

func (r errorRow) Scan(...any) error { return fmt.Errorf("%w", r.err) }
