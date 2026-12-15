package config

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"clothp/internal/sms"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Mode                           string
	Listen                         string
	ReadHeaderTimeout              time.Duration
	NodeID                         string
	JWTSecret                      string
	BootstrapAdminPassword         string
	BootstrapPlatformAdminPassword string
	AttachmentDir                  string
	/* SRS 直播：录制文件目录（与 SRS 容器挂载同一宿主机目录）与推流服务器地址（host:port，拼 RTMP 推流/播放地址） */
	LiveRecordingDir string
	LiveRTMPServer   string
	/* KBIndexFile 平台知识库索引文件（kb 工具生成、部署时上传）；文件不存在时知识库接口返回空结果。 */
	KBIndexFile string
	// PublicBaseURL 用于生成二维码中的扫码地址（例如 http://192.168.1.10:18379）。
	// 为空时按请求的 Origin/Referer/Host 推导，适合局域网直接访问 Web 端。
	PublicBaseURL  string
	AccessTokenTTL time.Duration
	/* AccessTokenExtensionTTL 访问令牌过期但最近有操作时换发新令牌并延长的有效期（默认 30 分钟） */
	AccessTokenExtensionTTL time.Duration
	/* AccessTokenCheckTTL 访问令牌活跃检测窗口（默认 30 分钟）：窗口内有操作不注销，超过才吊销会话 */
	AccessTokenCheckTTL time.Duration
	OfflineSessionTTL   time.Duration
	Database            Database
	/* SecureDatabase 非空时启用双库（plain=Database，secure=SecureDatabase）；
	 * 为空时保持单库行为，write_mode 强制 plain_only。 */
	SecureDatabase *Database
	DataStore      DataStoreConfig
	Crypto         CryptoConfig
	SMS            sms.Settings
	RateLimit      RateLimitConfig
	AI             AIConfig
}

/* AIConfig AI 能力（知识库问答等）：OpenAI 兼容接口。
 * base_url 为空或 chat_model 为空时 AI 功能不可用（接口返回 AI_NOT_CONFIGURED）。
 * API Key 只从环境变量读取，不落配置文件。
 * providers 非空时按配置顺序展开为模型链（可混合多家提供方，如 OpenRouter + 火山方舟），
 * 此时 base_url/chat_model/fallback_models 不再使用。 */
type AIConfig struct {
	BaseURL        string
	APIKeyEnv      string
	ChatModel      string
	FallbackModels []string // 主模型不可用时依次尝试
	Providers      []AIProviderConfig
	EmbedModel     string
	TimeoutMS      int
}

/* AIProviderConfig 一家模型提供方（OpenAI 兼容 /chat/completions）：
 * 接口地址、Key 环境变量名与按优先级排列的模型列表。 */
type AIProviderConfig struct {
	Name      string   // 提供方名称（仅用于文档/日志），如 openrouter、volc
	BaseURL   string   // 如 https://ark.cn-beijing.volces.com/api/v3
	APIKeyEnv string   // 如 ARK_API_KEY（支持 _2.._9 多 Key 自动发现）
	Models    []string // 该提供方的模型 ID 列表（按优先级）
}

/* RateLimitConfig 服务端全局限流（当前云服务器单实例口径，进程内滚动窗口计数）：
 * API 访问总量、新用户与新租户的新增速率分别限制，健康检查豁免。 */
type RateLimitConfig struct {
	APIWindow         time.Duration
	APIMaxRequests    int
	UserWindow        time.Duration
	UserMaxRequests   int
	TenantWindow      time.Duration
	TenantMaxRequests int
}

type Database struct {
	Host     string
	Port     int
	Name     string
	User     string
	Password string
	SSLMode  string
	MaxConns int
}

/* DataStoreConfig 双库存储口径（设计 3.1/3.2）：默认 write_mode=both、read_source=secure。 */
type DataStoreConfig struct {
	ReadSource               string // secure（默认）| plain
	WriteMode                string // both（默认）| plain_only | secure_only
	AllowDegradedRead        bool
	ReconcileIntervalSeconds int
}

/* CryptoConfig 信封加密与密钥提供方（设计 3.2/3.4）。 */
type CryptoConfig struct {
	EnvelopeVersion string // 如 v1
	DataAlgorithm   string // AES-256-GCM
	WrapAlgorithm   string // RSA-3072-OAEP-SHA256
	KMSProvider     string // softhsm2（测试）| cloud_kms（预留）| local（仅迁移旧数据）
	SoftHSM2        SoftHSM2Config
	CloudKMS        CloudKMSConfig
}

type SoftHSM2Config struct {
	PKCS11ModuleEnv string // 环境变量名，模块路径只从环境注入（本地 PKCS#11 模式）
	TokenLabel      string // 落库 KeyWrapRef 的 token 标识（两种模式都用）
	PINEnv          string // 环境变量名，PIN 只从环境注入（本地 PKCS#11 模式）
	KeyLabelPrefix  string
	/* 远程模式（server_url 非空时生效）：经 HTTP 调用 hsm-sign-service 做密钥包装/解包
	 * （实现参考 softhsm-2.6-go/client-example），无需本机 PKCS#11 库。 */
	ServerURL  string
	APIKeyEnv  string // 环境变量名，X-API-Key 只从环境注入
	CACertFile string // 自签 TLS 的服务端 CA 证书（可选）
	TimeoutMS  int    // 远程调用超时毫秒（默认 10000）
	/* 租户密钥自动开通（可选）：未开通租户（服务端 404）自动经 SSH 执行 add-tenant.sh。
	 * 留空则不自动开通（未开通租户报 KEY_UNAVAILABLE，需运维手工开通）。 */
	SSHTarget       string // 如 root@服务器IP（需免密）；生产后端与 HSM 同机可用 root@127.0.0.1
	ProvisionScript string // 服务端开通脚本路径（默认 /app/HSM/softhsm2/scripts/add-tenant.sh）
}

type CloudKMSConfig struct {
	Provider    string
	Region      string
	KeyIDPrefix string
}

type fileConfig struct {
	Mode          string `yaml:"mode"`
	PublicBaseURL string `yaml:"public_base_url"`
	Server        struct {
		Listen              string `yaml:"listen"`
		ReadHeaderTimeoutMS int    `yaml:"read_header_timeout_ms"`
	} `yaml:"server"`
	Node struct {
		ID string `yaml:"id"`
	} `yaml:"node"`
	Storage struct {
		AttachmentDir string `yaml:"attachment_dir"`
	} `yaml:"storage"`
	Live struct {
		RecordingDir string `yaml:"recording_dir"`
		RTMPServer   string `yaml:"rtmp_server"`
	} `yaml:"live"`
	Security struct {
		AccessTokenMinutes          int `yaml:"access_token_minutes"`
		AccessTokenExtensionMinutes int `yaml:"access_token_extension_minutes"`
		AccessTokenCheckMinutes     int `yaml:"access_token_check_minutes"`
		OfflineSessionHours         int `yaml:"offline_session_hours"`
	} `yaml:"security"`
	Database struct {
		Host     string `yaml:"host"`
		Port     int    `yaml:"port"`
		Name     string `yaml:"name"`
		User     string `yaml:"user"`
		Password string `yaml:"password"`
		SSLMode  string `yaml:"sslmode"`
		MaxConns int    `yaml:"max_conns"`
	} `yaml:"database"`
	Databases struct {
		Plain  fileDatabase `yaml:"plain"`
		Secure fileDatabase `yaml:"secure"`
	} `yaml:"databases"`
	DataStore struct {
		ReadSource               string `yaml:"read_source"`
		WriteMode                string `yaml:"write_mode"`
		AllowDegradedRead        bool   `yaml:"allow_degraded_read"`
		ReconcileIntervalSeconds int    `yaml:"reconcile_interval_seconds"`
	} `yaml:"data_store"`
	Crypto struct {
		EnvelopeVersion string `yaml:"envelope_version"`
		DataAlgorithm   string `yaml:"data_algorithm"`
		WrapAlgorithm   string `yaml:"wrap_algorithm"`
		KMSProvider     string `yaml:"kms_provider"`
		SoftHSM2        struct {
			PKCS11ModuleEnv string `yaml:"pkcs11_module_env"`
			TokenLabel      string `yaml:"token_label"`
			PINEnv          string `yaml:"pin_env"`
			KeyLabelPrefix  string `yaml:"key_label_prefix"`
			ServerURL       string `yaml:"server_url"`
			APIKeyEnv       string `yaml:"api_key_env"`
			CACertFile      string `yaml:"ca_cert_file"`
			TimeoutMS       int    `yaml:"timeout_ms"`
			SSHTarget       string `yaml:"ssh_target"`
			ProvisionScript string `yaml:"provision_script"`
		} `yaml:"softhsm2"`
		CloudKMS struct {
			Provider    string `yaml:"provider"`
			Region      string `yaml:"region"`
			KeyIDPrefix string `yaml:"key_id_prefix"`
		} `yaml:"cloud_kms"`
	} `yaml:"crypto"`
	SMS       sms.Settings `yaml:"sms"`
	RateLimit struct {
		APIWindowMinutes    int `yaml:"api_window_minutes"`
		APIMaxRequests      int `yaml:"api_max_requests"`
		UserWindowMinutes   int `yaml:"user_window_minutes"`
		UserMaxRequests     int `yaml:"user_max_requests"`
		TenantWindowMinutes int `yaml:"tenant_window_minutes"`
		TenantMaxRequests   int `yaml:"tenant_max_requests"`
	} `yaml:"rate_limit"`
	AI struct {
		BaseURL        string   `yaml:"base_url"`
		APIKeyEnv      string   `yaml:"api_key_env"`
		ChatModel      string   `yaml:"chat_model"`
		FallbackModels []string `yaml:"fallback_models"`
		Providers      []struct {
			Name      string   `yaml:"name"`
			BaseURL   string   `yaml:"base_url"`
			APIKeyEnv string   `yaml:"api_key_env"`
			Models    []string `yaml:"models"`
		} `yaml:"providers"`
		EmbedModel string `yaml:"embed_model"`
		TimeoutMS  int    `yaml:"timeout_ms"`
	} `yaml:"ai"`
}

type fileDatabase struct {
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	Name        string `yaml:"name"`
	User        string `yaml:"user"`
	Password    string `yaml:"password"`
	PasswordEnv string `yaml:"password_env"`
	SSLMode     string `yaml:"sslmode"`
	MaxConns    int    `yaml:"max_conns"`
}

func defaults() Config {
	return Config{
		Mode: "center", Listen: ":18390", ReadHeaderTimeout: 10 * time.Second,
		NodeID: "center-local", JWTSecret: "local-development-only-change-me",
		BootstrapAdminPassword: "ChangeMe123!", BootstrapPlatformAdminPassword: "PlatformAdmin123!", AttachmentDir: "data/attachments",
		LiveRecordingDir: "data/live-recordings",
		KBIndexFile:      "kb-index.json",
		AccessTokenTTL:   2 * time.Hour, AccessTokenExtensionTTL: 30 * time.Minute, AccessTokenCheckTTL: 30 * time.Minute, OfflineSessionTTL: 7 * 24 * time.Hour,
		Database:  Database{Host: "localhost", Port: 5432, Name: "clothpm", User: "postgres", SSLMode: "disable", MaxConns: 20},
		DataStore: DataStoreConfig{ReadSource: "secure", WriteMode: "both", ReconcileIntervalSeconds: 60},
		Crypto: CryptoConfig{
			EnvelopeVersion: "v1", DataAlgorithm: "AES-256-GCM", WrapAlgorithm: "RSA-3072-OAEP-SHA256",
			KMSProvider: "local", // 未配置 SoftHSM2/云 KMS 时仅用于迁移旧数据，不得用于新密钥
			SoftHSM2: SoftHSM2Config{
				TokenLabel: "yzws-mes-test", KeyLabelPrefix: "yzws-tenant-", TimeoutMS: 10000,
			},
			CloudKMS: CloudKMSConfig{},
		},
		SMS: sms.Settings{CooldownSeconds: 60, FailureThreshold: 3, UsageFile: "data/sms_usage.json"},
		RateLimit: RateLimitConfig{
			APIWindow: 5 * time.Minute, APIMaxRequests: 1000,
			UserWindow: 30 * time.Minute, UserMaxRequests: 1,
			TenantWindow: 30 * time.Minute, TenantMaxRequests: 1,
		},
		AI: AIConfig{
			BaseURL:   "https://openrouter.ai/api/v1",
			APIKeyEnv: "OPENROUTER_API_KEY",
			ChatModel: "nvidia/nemotron-3-ultra-550b-a55b:free",
			// 2026-12-15 从云服务器实测：以下模型均可用；GLM 为中文优化模型，上游限流时自动跳过。
			FallbackModels: []string{
				"z-ai/glm-5.3:free",
				"nvidia/nemotron-3.5-lightning:free",
				"recursive/flint-v1.1:free",
				"liquid/lfm-3-1.7b:free",
			},
			TimeoutMS: 60000,
		},
	}
}

// Load 加载配置。explicitPath 为启动时 -config 指定的配置文件路径（也可通过
// CLOTHP_CONFIG 环境变量指定）。指定了配置文件时该文件必须存在，且文件中的
// 配置项优先于环境变量（环境变量仅填充文件未配置的项）；未指定时读取默认的
// config.yaml（可选），环境变量优先。
func Load(explicitPath string) (Config, error) {
	cfg := defaults()
	path := explicitPath
	if path == "" {
		path = os.Getenv("CLOTHP_CONFIG")
	}
	if path != "" {
		fromFile, err := readFileConfig(path)
		if err != nil {
			return Config{}, err
		}
		applyEnv(&cfg)
		cfg.Database.Password = os.Getenv("CLOTHP_DB_PASSWORD")
		applyFile(&cfg, fromFile)
		if cfg.SecureDatabase != nil && cfg.SecureDatabase.Password == "" {
			cfg.SecureDatabase.Password = os.Getenv("CLOTHP_DB_SECURE_PASSWORD")
		}
		log.Printf("config: using specified file %s (file values take precedence over environment)", path)
	} else {
		body, err := os.ReadFile("config.yaml")
		if err == nil {
			var fromFile fileConfig
			decoder := yaml.NewDecoder(bytes.NewReader(body))
			decoder.KnownFields(true)
			if err := decoder.Decode(&fromFile); err != nil {
				return Config{}, fmt.Errorf("parse config %s: %w", "config.yaml", err)
			}
			applyFile(&cfg, fromFile)
			log.Printf("config: using default file config.yaml (environment takes precedence)")
		} else if !os.IsNotExist(err) {
			return Config{}, fmt.Errorf("read config %s: %w", "config.yaml", err)
		}
		applyEnv(&cfg)
		if envPassword := os.Getenv("CLOTHP_DB_PASSWORD"); envPassword != "" {
			cfg.Database.Password = envPassword
		}
		if cfg.SecureDatabase != nil && cfg.SecureDatabase.Password == "" {
			cfg.SecureDatabase.Password = os.Getenv("CLOTHP_DB_SECURE_PASSWORD")
		}
	}
	/* 未配置 secure 库时保持单库行为：只写明文库、从明文库读取 */
	if cfg.SecureDatabase == nil {
		cfg.DataStore.WriteMode = "plain_only"
		cfg.DataStore.ReadSource = "plain"
	}
	if err := validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func readFileConfig(path string) (fileConfig, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return fileConfig{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var fromFile fileConfig
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	decoder.KnownFields(true)
	if err := decoder.Decode(&fromFile); err != nil {
		return fileConfig{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return fromFile, nil
}

func applyFile(cfg *Config, file fileConfig) {
	if file.Mode != "" {
		cfg.Mode = file.Mode
	}
	if file.PublicBaseURL != "" {
		cfg.PublicBaseURL = file.PublicBaseURL
	}
	if file.Server.Listen != "" {
		cfg.Listen = file.Server.Listen
	}
	if file.Server.ReadHeaderTimeoutMS > 0 {
		cfg.ReadHeaderTimeout = time.Duration(file.Server.ReadHeaderTimeoutMS) * time.Millisecond
	}
	if file.Node.ID != "" {
		cfg.NodeID = file.Node.ID
	}
	if file.Storage.AttachmentDir != "" {
		cfg.AttachmentDir = file.Storage.AttachmentDir
	}
	if file.Live.RecordingDir != "" {
		cfg.LiveRecordingDir = file.Live.RecordingDir
	}
	if file.Live.RTMPServer != "" {
		cfg.LiveRTMPServer = file.Live.RTMPServer
	}
	if file.Security.AccessTokenMinutes > 0 {
		cfg.AccessTokenTTL = time.Duration(file.Security.AccessTokenMinutes) * time.Minute
	}
	if file.Security.AccessTokenExtensionMinutes > 0 {
		cfg.AccessTokenExtensionTTL = time.Duration(file.Security.AccessTokenExtensionMinutes) * time.Minute
	}
	if file.Security.AccessTokenCheckMinutes > 0 {
		cfg.AccessTokenCheckTTL = time.Duration(file.Security.AccessTokenCheckMinutes) * time.Minute
	}
	if file.Security.OfflineSessionHours > 0 {
		cfg.OfflineSessionTTL = time.Duration(file.Security.OfflineSessionHours) * time.Hour
	}
	if file.Database.Host != "" {
		cfg.Database.Host = file.Database.Host
	}
	if file.Database.Port > 0 {
		cfg.Database.Port = file.Database.Port
	}
	if file.Database.Name != "" {
		cfg.Database.Name = file.Database.Name
	}
	if file.Database.User != "" {
		cfg.Database.User = file.Database.User
	}
	if file.Database.Password != "" {
		cfg.Database.Password = file.Database.Password
	}
	if file.Database.SSLMode != "" {
		cfg.Database.SSLMode = file.Database.SSLMode
	}
	if file.Database.MaxConns > 0 {
		cfg.Database.MaxConns = file.Database.MaxConns
	}
	/* 双库：databases.plain 覆盖明文库；databases.secure 存在时启用双库 */
	if file.Databases.Plain.Host != "" {
		applyDatabase(&cfg.Database, file.Databases.Plain)
	}
	if file.Databases.Secure.Host != "" {
		secure := cfg.Database
		applyDatabase(&secure, file.Databases.Secure)
		cfg.SecureDatabase = &secure
	}
	if file.DataStore.ReadSource != "" {
		cfg.DataStore.ReadSource = file.DataStore.ReadSource
	}
	if file.DataStore.WriteMode != "" {
		cfg.DataStore.WriteMode = file.DataStore.WriteMode
	}
	cfg.DataStore.AllowDegradedRead = file.DataStore.AllowDegradedRead
	if file.DataStore.ReconcileIntervalSeconds > 0 {
		cfg.DataStore.ReconcileIntervalSeconds = file.DataStore.ReconcileIntervalSeconds
	}
	if file.Crypto.EnvelopeVersion != "" {
		cfg.Crypto.EnvelopeVersion = file.Crypto.EnvelopeVersion
	}
	if file.Crypto.DataAlgorithm != "" {
		cfg.Crypto.DataAlgorithm = file.Crypto.DataAlgorithm
	}
	if file.Crypto.WrapAlgorithm != "" {
		cfg.Crypto.WrapAlgorithm = file.Crypto.WrapAlgorithm
	}
	if file.Crypto.KMSProvider != "" {
		cfg.Crypto.KMSProvider = file.Crypto.KMSProvider
	}
	if file.Crypto.SoftHSM2.PKCS11ModuleEnv != "" {
		cfg.Crypto.SoftHSM2.PKCS11ModuleEnv = file.Crypto.SoftHSM2.PKCS11ModuleEnv
	}
	if file.Crypto.SoftHSM2.TokenLabel != "" {
		cfg.Crypto.SoftHSM2.TokenLabel = file.Crypto.SoftHSM2.TokenLabel
	}
	if file.Crypto.SoftHSM2.PINEnv != "" {
		cfg.Crypto.SoftHSM2.PINEnv = file.Crypto.SoftHSM2.PINEnv
	}
	if file.Crypto.SoftHSM2.KeyLabelPrefix != "" {
		cfg.Crypto.SoftHSM2.KeyLabelPrefix = file.Crypto.SoftHSM2.KeyLabelPrefix
	}
	if file.Crypto.SoftHSM2.ServerURL != "" {
		cfg.Crypto.SoftHSM2.ServerURL = file.Crypto.SoftHSM2.ServerURL
	}
	if file.Crypto.SoftHSM2.APIKeyEnv != "" {
		cfg.Crypto.SoftHSM2.APIKeyEnv = file.Crypto.SoftHSM2.APIKeyEnv
	}
	if file.Crypto.SoftHSM2.CACertFile != "" {
		cfg.Crypto.SoftHSM2.CACertFile = file.Crypto.SoftHSM2.CACertFile
	}
	if file.Crypto.SoftHSM2.TimeoutMS > 0 {
		cfg.Crypto.SoftHSM2.TimeoutMS = file.Crypto.SoftHSM2.TimeoutMS
	}
	if file.Crypto.SoftHSM2.SSHTarget != "" {
		cfg.Crypto.SoftHSM2.SSHTarget = file.Crypto.SoftHSM2.SSHTarget
	}
	if file.Crypto.SoftHSM2.ProvisionScript != "" {
		cfg.Crypto.SoftHSM2.ProvisionScript = file.Crypto.SoftHSM2.ProvisionScript
	}
	if file.Crypto.CloudKMS.Provider != "" {
		cfg.Crypto.CloudKMS.Provider = file.Crypto.CloudKMS.Provider
	}
	if file.Crypto.CloudKMS.Region != "" {
		cfg.Crypto.CloudKMS.Region = file.Crypto.CloudKMS.Region
	}
	if file.Crypto.CloudKMS.KeyIDPrefix != "" {
		cfg.Crypto.CloudKMS.KeyIDPrefix = file.Crypto.CloudKMS.KeyIDPrefix
	}
	/* 短信服务商：文件里配置了才覆盖默认值，未配置时保持演示模式 */
	if len(file.SMS.Providers) > 0 {
		cfg.SMS.Providers = file.SMS.Providers
	}
	if file.SMS.CooldownSeconds > 0 {
		cfg.SMS.CooldownSeconds = file.SMS.CooldownSeconds
	}
	if file.SMS.FailureThreshold > 0 {
		cfg.SMS.FailureThreshold = file.SMS.FailureThreshold
	}
	if file.SMS.UsageFile != "" {
		cfg.SMS.UsageFile = file.SMS.UsageFile
	}
	/* 全局限流：文件里配置了才覆盖默认值（云服务器现有 config.yaml 未配置时保持默认口径） */
	if file.RateLimit.APIWindowMinutes > 0 {
		cfg.RateLimit.APIWindow = time.Duration(file.RateLimit.APIWindowMinutes) * time.Minute
	}
	if file.RateLimit.APIMaxRequests > 0 {
		cfg.RateLimit.APIMaxRequests = file.RateLimit.APIMaxRequests
	}
	if file.RateLimit.UserWindowMinutes > 0 {
		cfg.RateLimit.UserWindow = time.Duration(file.RateLimit.UserWindowMinutes) * time.Minute
	}
	if file.RateLimit.UserMaxRequests > 0 {
		cfg.RateLimit.UserMaxRequests = file.RateLimit.UserMaxRequests
	}
	if file.RateLimit.TenantWindowMinutes > 0 {
		cfg.RateLimit.TenantWindow = time.Duration(file.RateLimit.TenantWindowMinutes) * time.Minute
	}
	if file.RateLimit.TenantMaxRequests > 0 {
		cfg.RateLimit.TenantMaxRequests = file.RateLimit.TenantMaxRequests
	}
	if file.AI.BaseURL != "" {
		cfg.AI.BaseURL = file.AI.BaseURL
	}
	if file.AI.APIKeyEnv != "" {
		cfg.AI.APIKeyEnv = file.AI.APIKeyEnv
	}
	if file.AI.ChatModel != "" {
		cfg.AI.ChatModel = file.AI.ChatModel
	}
	if len(file.AI.FallbackModels) > 0 {
		cfg.AI.FallbackModels = file.AI.FallbackModels
	}
	if len(file.AI.Providers) > 0 {
		providers := make([]AIProviderConfig, 0, len(file.AI.Providers))
		for _, p := range file.AI.Providers {
			providers = append(providers, AIProviderConfig{Name: p.Name, BaseURL: p.BaseURL, APIKeyEnv: p.APIKeyEnv, Models: p.Models})
		}
		cfg.AI.Providers = providers
	}
	if file.AI.EmbedModel != "" {
		cfg.AI.EmbedModel = file.AI.EmbedModel
	}
	if file.AI.TimeoutMS > 0 {
		cfg.AI.TimeoutMS = file.AI.TimeoutMS
	}
}

/* applyDatabase 用文件中的数据库段覆盖目标配置；password_env 指定的环境变量优先。 */
func applyDatabase(target *Database, in fileDatabase) {
	if in.Host != "" {
		target.Host = in.Host
	}
	if in.Port > 0 {
		target.Port = in.Port
	}
	if in.Name != "" {
		target.Name = in.Name
	}
	if in.User != "" {
		target.User = in.User
	}
	if in.Password != "" {
		target.Password = in.Password
	}
	if in.PasswordEnv != "" {
		target.Password = os.Getenv(in.PasswordEnv)
	}
	if in.SSLMode != "" {
		target.SSLMode = in.SSLMode
	}
	if in.MaxConns > 0 {
		target.MaxConns = in.MaxConns
	}
}

func applyEnv(cfg *Config) {
	cfg.Mode = env("CLOTHP_MODE", cfg.Mode)
	cfg.Listen = env("CLOTHP_LISTEN", cfg.Listen)
	cfg.NodeID = env("CLOTHP_NODE_ID", cfg.NodeID)
	cfg.AttachmentDir = env("CLOTHP_ATTACHMENT_DIR", cfg.AttachmentDir)
	cfg.LiveRecordingDir = env("CLOTHP_LIVE_RECORDING_DIR", cfg.LiveRecordingDir)
	cfg.LiveRTMPServer = env("CLOTHP_LIVE_RTMP_SERVER", cfg.LiveRTMPServer)
	cfg.KBIndexFile = env("CLOTHP_KB_INDEX_FILE", cfg.KBIndexFile)
	cfg.PublicBaseURL = env("CLOTHP_PUBLIC_BASE_URL", cfg.PublicBaseURL)
	cfg.JWTSecret = env("CLOTHP_JWT_SECRET", cfg.JWTSecret)
	cfg.BootstrapAdminPassword = env("CLOTHP_ADMIN_PASSWORD", cfg.BootstrapAdminPassword)
	cfg.BootstrapPlatformAdminPassword = env("CLOTHP_PLATFORM_ADMIN_PASSWORD", cfg.BootstrapPlatformAdminPassword)
	cfg.ReadHeaderTimeout = time.Duration(envInt("CLOTHP_READ_HEADER_TIMEOUT_MS", int(cfg.ReadHeaderTimeout.Milliseconds()))) * time.Millisecond
	cfg.AccessTokenTTL = time.Duration(envInt("CLOTHP_ACCESS_TOKEN_MINUTES", int(cfg.AccessTokenTTL.Minutes()))) * time.Minute
	cfg.AccessTokenExtensionTTL = time.Duration(envInt("CLOTHP_ACCESS_TOKEN_EXTENSION_MINUTES", int(cfg.AccessTokenExtensionTTL.Minutes()))) * time.Minute
	cfg.AccessTokenCheckTTL = time.Duration(envInt("CLOTHP_ACCESS_TOKEN_CHECK_MINUTES", int(cfg.AccessTokenCheckTTL.Minutes()))) * time.Minute
	cfg.OfflineSessionTTL = time.Duration(envInt("CLOTHP_OFFLINE_SESSION_HOURS", int(cfg.OfflineSessionTTL.Hours()))) * time.Hour
	cfg.Database.Host = env("DB_HOST", cfg.Database.Host)
	cfg.Database.Port = envInt("DB_PORT", cfg.Database.Port)
	cfg.Database.Name = env("DB_NAME", cfg.Database.Name)
	cfg.Database.User = env("DB_USER", cfg.Database.User)
	cfg.Database.SSLMode = env("DB_SSLMODE", cfg.Database.SSLMode)
	cfg.Database.MaxConns = envInt("DB_MAX_CONNS", cfg.Database.MaxConns)
	cfg.DataStore.ReadSource = env("CLOTHP_READ_SOURCE", cfg.DataStore.ReadSource)
	cfg.DataStore.WriteMode = env("CLOTHP_WRITE_MODE", cfg.DataStore.WriteMode)
	cfg.Crypto.SoftHSM2.ServerURL = env("CLOTHP_HSM_SERVER_URL", cfg.Crypto.SoftHSM2.ServerURL)
	cfg.Crypto.SoftHSM2.SSHTarget = env("CLOTHP_HSM_SSH_TARGET", cfg.Crypto.SoftHSM2.SSHTarget)
	cfg.AI.BaseURL = env("CLOTHP_AI_BASE_URL", cfg.AI.BaseURL)
	cfg.AI.APIKeyEnv = env("CLOTHP_AI_API_KEY_ENV", cfg.AI.APIKeyEnv)
	cfg.AI.ChatModel = env("CLOTHP_AI_CHAT_MODEL", cfg.AI.ChatModel)
	if v := os.Getenv("CLOTHP_AI_FALLBACK_MODELS"); v != "" {
		cfg.AI.FallbackModels = splitList(v)
	}
	cfg.AI.EmbedModel = env("CLOTHP_AI_EMBED_MODEL", cfg.AI.EmbedModel)
	cfg.AI.TimeoutMS = envInt("CLOTHP_AI_TIMEOUT_MS", cfg.AI.TimeoutMS)
}

func validate(cfg Config) error {
	if cfg.Mode == "" || cfg.Listen == "" || cfg.NodeID == "" || cfg.AttachmentDir == "" {
		return fmt.Errorf("config mode, listen, node.id and storage.attachment_dir are required")
	}
	if cfg.Database.Host == "" || cfg.Database.Name == "" || cfg.Database.User == "" || cfg.Database.SSLMode == "" {
		return fmt.Errorf("config database host, name, user and sslmode are required")
	}
	if cfg.Database.Port < 1 || cfg.Database.Port > 65535 || cfg.Database.MaxConns < 1 {
		return fmt.Errorf("config database port or max_conns is invalid")
	}
	if cfg.ReadHeaderTimeout <= 0 || cfg.AccessTokenTTL <= 0 || cfg.AccessTokenExtensionTTL <= 0 || cfg.AccessTokenCheckTTL <= 0 || cfg.OfflineSessionTTL <= 0 {
		return fmt.Errorf("config timeouts and session durations must be positive")
	}
	if cfg.JWTSecret == "" || cfg.BootstrapAdminPassword == "" || cfg.BootstrapPlatformAdminPassword == "" {
		return fmt.Errorf("CLOTHP_JWT_SECRET, CLOTHP_ADMIN_PASSWORD and CLOTHP_PLATFORM_ADMIN_PASSWORD cannot be empty")
	}
	/* 双库存储口径与密钥提供方（设计 3.1/3.2） */
	switch cfg.DataStore.ReadSource {
	case "secure", "plain":
	default:
		return fmt.Errorf("config data_store.read_source must be secure or plain")
	}
	switch cfg.DataStore.WriteMode {
	case "both", "plain_only", "secure_only":
	default:
		return fmt.Errorf("config data_store.write_mode must be both, plain_only or secure_only")
	}
	if cfg.SecureDatabase != nil {
		if cfg.SecureDatabase.Host == "" || cfg.SecureDatabase.Name == "" || cfg.SecureDatabase.User == "" || cfg.SecureDatabase.SSLMode == "" {
			return fmt.Errorf("config databases.secure host, name, user and sslmode are required")
		}
		/* 单写 + 对端读取会产生旧数据读取，必须显式允许降级（设计 3.2 启动校验） */
		degraded := (cfg.DataStore.WriteMode == "plain_only" && cfg.DataStore.ReadSource == "secure") ||
			(cfg.DataStore.WriteMode == "secure_only" && cfg.DataStore.ReadSource == "plain")
		if degraded && !cfg.DataStore.AllowDegradedRead {
			return fmt.Errorf("config read_source=%s with write_mode=%s requires data_store.allow_degraded_read=true", cfg.DataStore.ReadSource, cfg.DataStore.WriteMode)
		}
	}
	switch cfg.Crypto.KMSProvider {
	case "softhsm2", "cloud_kms", "local":
	default:
		return fmt.Errorf("config crypto.kms_provider must be softhsm2, cloud_kms or local")
	}
	if cfg.RateLimit.APIWindow <= 0 || cfg.RateLimit.APIMaxRequests < 1 ||
		cfg.RateLimit.UserWindow <= 0 || cfg.RateLimit.UserMaxRequests < 1 ||
		cfg.RateLimit.TenantWindow <= 0 || cfg.RateLimit.TenantMaxRequests < 1 {
		return fmt.Errorf("config rate_limit windows must be positive and max requests at least 1")
	}
	if cfg.Crypto.KMSProvider == "softhsm2" {
		if cfg.Crypto.SoftHSM2.TokenLabel == "" {
			return fmt.Errorf("config crypto.softhsm2 token_label is required when kms_provider=softhsm2")
		}
		if cfg.Crypto.SoftHSM2.ServerURL != "" {
			/* 远程模式：密钥材料经网络传输，X-API-Key 必须配置（值从 api_key_env 注入） */
			if cfg.Crypto.SoftHSM2.APIKeyEnv == "" {
				return fmt.Errorf("config crypto.softhsm2 api_key_env is required when server_url is set")
			}
		} else if cfg.Crypto.SoftHSM2.PKCS11ModuleEnv == "" || cfg.Crypto.SoftHSM2.PINEnv == "" {
			return fmt.Errorf("config crypto.softhsm2 pkcs11_module_env and pin_env are required in local PKCS#11 mode (server_url empty)")
		}
	}
	return nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	value, err := strconv.Atoi(os.Getenv(key))
	if err != nil || value == 0 {
		return fallback
	}
	return value
}

// splitList 解析逗号分隔的列表（如 CLOTHP_AI_FALLBACK_MODELS）。
func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
