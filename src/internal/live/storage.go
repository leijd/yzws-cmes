package live

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"clothp/internal/httpapi"
)

/* 直播内容存储配额：SRS 视频、照片、封存证据的总占用上限（默认 1GB）。
 * 统计口径 = live_media 记录的文件大小（数据库权威值）+ live-evidence 证据文件实际大小；
 * 上传前预检（当前占用 + 本次大小 > 上限即拒绝），结束后按实际落盘再复核。
 * 限额可通过 CLOTHP_LIVE_STORAGE_QUOTA_MB 覆盖，默认 1024MB。 */

const defaultLiveQuotaMB int64 = 1024

var quotaOnce sync.Once
var quotaBytes int64

func (s *server) storageQuotaBytes() int64 {
	quotaOnce.Do(func() {
		quotaBytes = defaultLiveQuotaMB << 20
		if v := os.Getenv("CLOTHP_LIVE_STORAGE_QUOTA_MB"); v != "" {
			var mb int64
			for _, ch := range v {
				if ch < '0' || ch > '9' {
					return
				}
				mb = mb*10 + int64(ch-'0')
			}
			if mb > 0 {
				quotaBytes = mb << 20
			}
		}
	})
	return quotaBytes
}

// usedBytes 统计租户直播内容占用：live_media 记录大小 + live-evidence 证据文件实际大小。
func (s *server) usedBytes(ctx context.Context, tenantID string) (int64, error) {
	var mediaBytes int64
	if err := s.api.DBW.QueryRow(ctx, `SELECT COALESCE(SUM(size_bytes),0) FROM live_media WHERE tenant_id=$1`, tenantID).Scan(&mediaBytes); err != nil {
		return 0, err
	}
	evidenceBytes := dirSize(filepath.Join(s.api.Config.AttachmentDir, "live-evidence"))
	return mediaBytes + evidenceBytes, nil
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// ensureQuota 上传前预检：超出 1GB 上限即拒绝，返回可读错误。
func (s *server) ensureQuota(ctx context.Context, tenantID string, incoming int64) error {
	used, err := s.usedBytes(ctx, tenantID)
	if err != nil {
		return err
	}
	quota := s.storageQuotaBytes()
	if used+incoming > quota {
		return httpapi.Error(507, "LIVE_STORAGE_FULL", fmt.Sprintf(
			"直播内容存储已满：已用 %.1fMB / 上限 %.0fMB，请删除历史场次后再上传",
			float64(used)/(1<<20), float64(quota)/(1<<20)))
	}
	return nil
}

// storageView 存储概览（前端展示已用/上限/剩余）。
func (s *server) storageView(ctx context.Context, tenantID string) map[string]any {
	used, _ := s.usedBytes(ctx, tenantID)
	quota := s.storageQuotaBytes()
	percent := int64(0)
	if quota > 0 {
		percent = used * 100 / quota
	}
	return map[string]any{
		"used_bytes": used, "quota_bytes": quota,
		"used_mb": round1(used), "quota_mb": round1(quota), "percent": percent,
	}
}

func round1(bytes int64) float64 {
	return float64(bytes) / (1 << 20)
}
