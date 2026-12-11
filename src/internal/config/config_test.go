package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadSMSProviders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := `mode: center
server:
  listen: ":18390"
node:
  id: test-node
storage:
  attachment_dir: data/attachments
database:
  host: localhost
  port: 5432
  name: clothpm
  user: postgres
  password: test
  sslmode: disable
  max_conns: 20
sms:
  failure_threshold: 2
  cooldown_seconds: 30
  usage_file: "-"
  providers:
    - name: aliyun
      url: http://adapter-a/send
      weight: 100
      daily_limit: 50
      enabled: true
      extra:
        template_code: SMS_001
    - name: tencent
      url: http://adapter-b/send
      enabled: false
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.SMS.Providers) != 2 {
		t.Fatalf("expected 2 sms providers, got %d", len(cfg.SMS.Providers))
	}
	if cfg.SMS.FailureThreshold != 2 || cfg.SMS.CooldownSeconds != 30 || cfg.SMS.UsageFile != "-" {
		t.Fatalf("sms settings not applied: %+v", cfg.SMS)
	}
	first := cfg.SMS.Providers[0]
	if first.Name != "aliyun" || first.DailyLimit != 50 || first.Extra["template_code"] != "SMS_001" {
		t.Fatalf("first provider mis-parsed: %+v", first)
	}
	second := cfg.SMS.Providers[1]
	if second.Enabled == nil || *second.Enabled {
		t.Fatalf("second provider should be explicitly disabled: %+v", second)
	}
}

const minimalConfigYAML = `mode: center
server:
  listen: ":18390"
node:
  id: test-node
storage:
  attachment_dir: data/attachments
database:
  host: localhost
  port: 5432
  name: clothpm
  user: postgres
  password: test
  sslmode: disable
  max_conns: 20
`

func TestLoadRateLimitDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(minimalConfigYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RateLimit.APIWindow != 5*time.Minute || cfg.RateLimit.APIMaxRequests != 1000 ||
		cfg.RateLimit.UserWindow != 30*time.Minute || cfg.RateLimit.UserMaxRequests != 1 ||
		cfg.RateLimit.TenantWindow != 30*time.Minute || cfg.RateLimit.TenantMaxRequests != 1 {
		t.Fatalf("rate limit defaults not applied: %+v", cfg.RateLimit)
	}
}

func TestLoadRateLimitOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := minimalConfigYAML + `rate_limit:
  api_window_minutes: 10
  api_max_requests: 7
  user_window_minutes: 60
  user_max_requests: 3
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RateLimit.APIWindow != 10*time.Minute || cfg.RateLimit.APIMaxRequests != 7 ||
		cfg.RateLimit.UserWindow != 60*time.Minute || cfg.RateLimit.UserMaxRequests != 3 {
		t.Fatalf("rate limit overrides not applied: %+v", cfg.RateLimit)
	}
	/* 未配置的租户项保持默认 */
	if cfg.RateLimit.TenantWindow != 30*time.Minute || cfg.RateLimit.TenantMaxRequests != 1 {
		t.Fatalf("tenant rate limit should keep defaults: %+v", cfg.RateLimit)
	}
}
