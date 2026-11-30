package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/jackc/pgx/v5/pgconn"
)

/* DBWriteError 把底层写库错误归因成对客户端有意义的错误，避免"任何失败都报成重复"的误导。
 * side 标记失败发生的库（plain/secure/dualwrite），便于定位双库问题。 */
func DBWriteError(err error, side string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &AppError{
			Status:    http.StatusServiceUnavailable,
			Code:      "WRITE_TIMEOUT",
			Message:   "写入超时，未提交任何数据，请稍后原样重试",
			Retryable: true,
			Details:   map[string]any{"side": side, "cause": "timeout"},
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			return &AppError{
				Status:  http.StatusConflict,
				Code:    "DUPLICATE_VALUE",
				Message: "单号或编码重复，请更换后重试",
				Details: map[string]any{"side": side, "constraint": pgErr.ConstraintName},
			}
		case "23503": // foreign_key_violation
			return &AppError{
				Status:  http.StatusBadRequest,
				Code:    "INVALID_REFERENCE",
				Message: "引用的工单/仓库/物料不存在或已停用，请刷新选择",
				Details: map[string]any{"side": side, "constraint": pgErr.ConstraintName},
			}
		case "23502", "23514", "22P02", "22003": // not_null / check / 非法字面量 / 越界
			return &AppError{
				Status:  http.StatusBadRequest,
				Code:    "VALIDATION_ERROR",
				Message: "字段取值不合法，请检查后重试",
				Details: map[string]any{"side": side, "column": pgErr.ColumnName, "constraint": pgErr.ConstraintName},
			}
		case "40001", "40P01", "55P03", "55006", "57P01", "57014", "53300", "53400",
			"08000", "08001", "08003", "08004", "08006":
			return &AppError{
				Status:    http.StatusServiceUnavailable,
				Code:      "TRANSIENT_DB_ERROR",
				Message:   "数据库繁忙或连接中断，未提交任何数据，请稍后原样重试",
				Retryable: true,
				Details:   map[string]any{"side": side, "sqlstate": pgErr.Code},
			}
		}
		return err
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return &AppError{
			Status:    http.StatusServiceUnavailable,
			Code:      "TRANSIENT_DB_ERROR",
			Message:   "数据库连接中断，未提交任何数据，请稍后原样重试",
			Retryable: true,
			Details:   map[string]any{"side": side, "cause": "network"},
		}
	}
	return err
}
