package dualwrite

import "context"

/* ExecBoth 在双写事务的两库分别执行同一条 SQL；某库句柄为 nil（按 write_mode 不写入）时跳过。 */
func ExecBoth(ctx context.Context, tx *Tx, sql string, args ...any) error {
	if tx.Plain() != nil {
		if _, err := tx.Plain().Exec(ctx, sql, args...); err != nil {
			return err
		}
	}
	if tx.Secure() != nil {
		if _, err := tx.Secure().Exec(ctx, sql, args...); err != nil {
			return err
		}
	}
	return nil
}

/* ExecBothResult 同 ExecBoth，返回主写库（secure 优先，单库模式为 plain）的 RowsAffected，
 * 供乐观锁/存在性判断；镜像库执行出错照常失败回滚。 */
func ExecBothResult(ctx context.Context, tx *Tx, sql string, args ...any) (int64, error) {
	return ExecBothPairResult(ctx, tx, sql, sql, args, args)
}

/* ExecBothPairResult 两库执行不同 SQL（如敏感列口径不同），仍由统一双写入口完成，返回主写库影响行数。 */
func ExecBothPairResult(ctx context.Context, tx *Tx, plainSQL, secureSQL string, plainArgs, secureArgs []any) (int64, error) {
	var affected int64
	if tx.Plain() != nil {
		res, err := tx.Plain().Exec(ctx, plainSQL, plainArgs...)
		if err != nil {
			return 0, err
		}
		affected = res.RowsAffected()
	}
	if tx.Secure() != nil {
		res, err := tx.Secure().Exec(ctx, secureSQL, secureArgs...)
		if err != nil {
			return 0, err
		}
		affected = res.RowsAffected()
	}
	return affected, nil
}
