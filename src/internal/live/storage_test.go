package live

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func sync_OnceReset() sync.Once { return sync.Once{} }

// 配额默认 1GB，且可通过 CLOTHP_LIVE_STORAGE_QUOTA_MB 覆盖。
func TestStorageQuotaDefaultAndOverride(t *testing.T) {
	quotaOnce = sync_OnceReset()
	t.Setenv("CLOTHP_LIVE_STORAGE_QUOTA_MB", "")
	s := &server{}
	if got := s.storageQuotaBytes(); got != defaultLiveQuotaMB<<20 {
		t.Fatalf("default quota = %d, want %d", got, defaultLiveQuotaMB<<20)
	}

	quotaOnce = sync_OnceReset()
	t.Setenv("CLOTHP_LIVE_STORAGE_QUOTA_MB", "512")
	s2 := &server{}
	if got := s2.storageQuotaBytes(); got != 512<<20 {
		t.Fatalf("override quota = %d, want %d", got, int64(512)<<20)
	}
}

// dirSize 统计目录内所有文件字节数（证据目录占用口径）。
func TestDirSizeCountsFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.bin"), make([]byte, 500), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := dirSize(dir); got != 1500 {
		t.Fatalf("dirSize = %d, want 1500", got)
	}
}
