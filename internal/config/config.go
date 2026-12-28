// Package config 加载服务配置：YAML + ${ENV} 展开 + 合理默认值。
package config

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/corecraft-io/neuvoices/internal/pronounce"
)

// Config 是服务完整配置。
type Config struct {
	Name      string          `yaml:"Name"`
	Host      string          `yaml:"Host"`
	Port      int             `yaml:"Port"`
	LogLevel  string          `yaml:"LogLevel"`
	WebDir    string          `yaml:"WebDir"` // 前端构建产物目录（含 index.html）；为空或不存在时不托管静态文件
	Auth      AuthConfig      `yaml:"Auth"`
	TTS       TTSConfig       `yaml:"TTS"`
	RateLimit RateLimitConfig `yaml:"RateLimit"`
}

// RateLimitConfig 是合成接口按用户（Cookie 用户或 API Key）维度的限流参数。
// 两项都为 0 时不限制。
type RateLimitConfig struct {
	RequestsPerMinute    int `yaml:"RequestsPerMinute"`    // 每用户每分钟最多合成请求数
	Burst                int `yaml:"Burst"`                // 瞬时突发上限；<=0 时默认等于 RequestsPerMinute
	MaxConcurrentPerUser int `yaml:"MaxConcurrentPerUser"` // 每用户同时执行/排队的合成任务上限；0 不限制
}

type AuthConfig struct {
	JwtSecret       string    `yaml:"JwtSecret"`
	CookieName      string    `yaml:"CookieName"`
	SessionTTLHours int       `yaml:"SessionTTLHours"`
	FrontendURL     string    `yaml:"FrontendURL"`
	CallbackBaseURL string    `yaml:"CallbackBaseURL"`
	CookieSecure    *bool     `yaml:"CookieSecure"`
	DevLogin        bool      `yaml:"DevLogin"`
	APIKey          string    `yaml:"APIKey"` // 非空时开启本地 API Key 鉴权（X-API-Key / Authorization: Bearer），身份映射 local
	Providers       Providers `yaml:"Providers"`
}

// Secure 决定 Cookie 是否带 Secure 标记：显式配置优先，否则按 FrontendURL 是否为 https 自动判断。
func (a AuthConfig) Secure() bool {
	if a.CookieSecure != nil {
		return *a.CookieSecure
	}
	return strings.HasPrefix(strings.ToLower(a.FrontendURL), "https://")
}

type Providers struct {
	Google ProviderConfig `yaml:"google"`
	GitHub ProviderConfig `yaml:"github"`
}

type ProviderConfig struct {
	ClientID     string `yaml:"ClientID"`
	ClientSecret string `yaml:"ClientSecret"`
}

type TTSConfig struct {
	ModelDir        string `yaml:"ModelDir"`
	VoicesDir       string `yaml:"VoicesDir"`
	FrontendDataDir string `yaml:"FrontendDataDir"`
	DataDir         string `yaml:"DataDir"`
	Threads         int    `yaml:"Threads"`
	NeuralEngine    string `yaml:"NeuralEngine"`
	MaxTextChars    int    `yaml:"MaxTextChars"`
	QueueSize       int    `yaml:"QueueSize"`
	// Pronunciations 是合成前的发音替换词典（原文 → 读法，如 "A股" → "诶股"）。
	// 可通过环境变量 NEUVOICES_PRONUNCIATIONS（JSON 对象）追加/覆盖。
	Pronunciations map[string]string `yaml:"Pronunciations"`
}

var envRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnv 展开 ${VAR}；未设置的环境变量替换为空字符串。
func expandEnv(s string) string {
	return envRe.ReplaceAllStringFunc(s, func(m string) string {
		name := envRe.FindStringSubmatch(m)[1]
		return os.Getenv(name)
	})
}

// DefaultPath 返回配置文件路径：优先 env NEUVOICES_CONFIG，其次 etc/neuvoices.yaml、../etc/neuvoices.yaml。
func DefaultPath() string {
	if p := os.Getenv("NEUVOICES_CONFIG"); p != "" {
		return p
	}
	for _, p := range []string{"etc/neuvoices.yaml", "../etc/neuvoices.yaml"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "etc/neuvoices.yaml"
}

// Load 读取并校验配置。
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置 %s 失败: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal([]byte(expandEnv(string(raw))), &cfg); err != nil {
		return nil, fmt.Errorf("解析配置 %s 失败: %w", path, err)
	}
	if err := cfg.applyEnvOverrides(); err != nil {
		return nil, err
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// applyEnvOverrides 处理无法直接写进 YAML 的环境变量覆盖项。
func (c *Config) applyEnvOverrides() error {
	raw := strings.TrimSpace(os.Getenv("NEUVOICES_PRONUNCIATIONS"))
	if raw == "" {
		return nil
	}
	extra, err := pronounce.ParseJSON(raw)
	if err != nil {
		return fmt.Errorf("解析环境变量 NEUVOICES_PRONUNCIATIONS 失败: %w", err)
	}
	if c.TTS.Pronunciations == nil {
		c.TTS.Pronunciations = make(map[string]string, len(extra))
	}
	for from, to := range extra {
		c.TTS.Pronunciations[from] = to
	}
	return nil
}

func (c *Config) applyDefaults() {
	if c.Name == "" {
		c.Name = "neuvoices"
	}
	if c.Host == "" {
		c.Host = "127.0.0.1"
	}
	if c.Port == 0 {
		c.Port = 8888
	}
	if c.WebDir == "" {
		c.WebDir = "./web/dist"
	}
	if c.Auth.CookieName == "" {
		c.Auth.CookieName = "nv_session"
	}
	if c.Auth.SessionTTLHours == 0 {
		c.Auth.SessionTTLHours = 168
	}
	if c.Auth.FrontendURL == "" {
		c.Auth.FrontendURL = "http://127.0.0.1:5173"
	}
	c.Auth.FrontendURL = strings.TrimRight(c.Auth.FrontendURL, "/")
	if c.Auth.CallbackBaseURL == "" {
		c.Auth.CallbackBaseURL = fmt.Sprintf("http://%s:%d", c.Host, c.Port)
	}
	c.Auth.CallbackBaseURL = strings.TrimRight(c.Auth.CallbackBaseURL, "/")

	if c.TTS.ModelDir == "" {
		c.TTS.ModelDir = "../neutts-mini-1"
	}
	if c.TTS.VoicesDir == "" {
		c.TTS.VoicesDir = "./assets/voices"
	}
	if c.TTS.FrontendDataDir == "" {
		c.TTS.FrontendDataDir = "./assets/neutts-data"
	}
	if c.TTS.DataDir == "" {
		c.TTS.DataDir = "./data"
	}
	if c.TTS.NeuralEngine == "" {
		c.TTS.NeuralEngine = "background"
	}
	if c.TTS.MaxTextChars == 0 {
		c.TTS.MaxTextChars = 600
	}
	if c.TTS.QueueSize == 0 {
		c.TTS.QueueSize = 4
	}
	if c.RateLimit.RequestsPerMinute > 0 && c.RateLimit.Burst <= 0 {
		c.RateLimit.Burst = c.RateLimit.RequestsPerMinute
	}
}

// Validate 校验必填项。
func (c *Config) Validate() error {
	if c.Auth.JwtSecret == "" {
		return fmt.Errorf("Auth.JwtSecret 不能为空（可设置环境变量 NEUVOICES_JWT_SECRET）")
	}
	if c.TTS.QueueSize < 0 {
		return fmt.Errorf("TTS.QueueSize 不能为负数")
	}
	if err := pronounce.Validate(c.TTS.Pronunciations); err != nil {
		return fmt.Errorf("TTS.Pronunciations 无效: %w", err)
	}
	if c.RateLimit.RequestsPerMinute < 0 {
		return fmt.Errorf("RateLimit.RequestsPerMinute 不能为负数")
	}
	if c.RateLimit.Burst < 0 {
		return fmt.Errorf("RateLimit.Burst 不能为负数")
	}
	if c.RateLimit.MaxConcurrentPerUser < 0 {
		return fmt.Errorf("RateLimit.MaxConcurrentPerUser 不能为负数")
	}
	return nil
}

// ProviderEnabled 判断某 provider 是否配置完整。
func (a AuthConfig) ProviderEnabled(name string) bool {
	switch name {
	case "google":
		return a.Providers.Google.ClientID != "" && a.Providers.Google.ClientSecret != ""
	case "github":
		return a.Providers.GitHub.ClientID != "" && a.Providers.GitHub.ClientSecret != ""
	default:
		return false
	}
}
