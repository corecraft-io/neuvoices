// Package server 是 neuvoices 的 HTTP/WebSocket 服务：基于 go-zero rest，
// 所有接口消息由 proto/neuvoices/v1 定义（REST 用 protojson，WS 用 protobuf 二进制帧）。
package server

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gorilla/websocket"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/proc"
	"github.com/zeromicro/go-zero/rest"

	"github.com/corecraft-io/neuvoices/internal/auth"
	"github.com/corecraft-io/neuvoices/internal/config"
	"github.com/corecraft-io/neuvoices/internal/ratelimit"
	"github.com/corecraft-io/neuvoices/internal/stats"
	"github.com/corecraft-io/neuvoices/internal/tts"
	"github.com/corecraft-io/neuvoices/internal/voice"
)

const Version = "0.1.0"

// Server 聚合配置、存储、认证、推理引擎与 go-zero rest 服务。
type Server struct {
	cfg       *config.Config
	engine    *tts.Engine
	engineErr error
	store     *voice.Store
	users     *auth.Store
	stats     *stats.Store
	tokens    *auth.Manager
	providers *auth.Registry
	queue     *synthQueue
	limiter   *ratelimit.Limiter
	upgrader  websocket.Upgrader
	httpSrv   *rest.Server
}

// New 装配依赖并注册路由；模型打开失败不会中断启动（health 会报告 engineReady=false）。
func New(cfg *config.Config) (*Server, error) {
	dbPath := filepath.Join(cfg.TTS.DataDir, "neuvoices.db")
	users, err := auth.OpenStore(dbPath)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 失败: %w", err)
	}
	statsStore, err := stats.OpenStore(dbPath)
	if err != nil {
		_ = users.Close()
		return nil, fmt.Errorf("打开统计存储失败: %w", err)
	}

	s := &Server{
		cfg:       cfg,
		store:     voice.NewStore(cfg.TTS.VoicesDir, cfg.TTS.DataDir),
		users:     users,
		stats:     statsStore,
		tokens:    auth.NewManager(cfg.Auth),
		providers: auth.NewRegistry(cfg.Auth),
		queue:     newSynthQueue(cfg.TTS.QueueSize),
		limiter: ratelimit.New(ratelimit.Config{
			RequestsPerMinute:    cfg.RateLimit.RequestsPerMinute,
			Burst:                cfg.RateLimit.Burst,
			MaxConcurrentPerUser: cfg.RateLimit.MaxConcurrentPerUser,
		}),
	}

	eng, err := tts.Open(tts.Config{
		ModelDir:     cfg.TTS.ModelDir,
		VoicesDir:    cfg.TTS.VoicesDir,
		DataDir:      cfg.TTS.FrontendDataDir,
		EncoderPath:  filepath.Join(cfg.TTS.ModelDir, "neutts-voice-encoder-q8_0.gguf"),
		Threads:      cfg.TTS.Threads,
		NeuralEngine: cfg.TTS.NeuralEngine,
	})
	if err != nil {
		logx.Errorf("推理引擎初始化失败（服务继续启动，合成接口将返回 503）: %v", err)
		s.engineErr = err
	} else {
		s.engine = eng
	}

	frontendHost := ""
	if u, err := url.Parse(cfg.Auth.FrontendURL); err == nil {
		frontendHost = u.Host
	}
	s.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 32 * 1024,
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				return true
			}
			u, err := url.Parse(origin)
			if err != nil {
				return false
			}
			if u.Host == r.Host || u.Host == frontendHost {
				return true
			}
			h := u.Hostname()
			return h == "localhost" || h == "127.0.0.1"
		},
	}

	rc := rest.RestConf{
		Host:         cfg.Host,
		Port:         cfg.Port,
		Timeout:      30000,
		MaxConns:     1000,
		MaxBytes:     16 << 20, // 克隆音色 base64 请求体上限
		CpuThreshold: 0,
	}
	rc.Name = cfg.Name
	rc.Middlewares = rest.MiddlewaresConf{
		Log:      true,
		Recover:  true,
		Timeout:  true,
		MaxBytes: true,
	}
	srv, err := rest.NewServer(rc, s.staticOptions()...)
	if err != nil {
		users.Close()
		_ = statsStore.Close()
		if eng != nil {
			eng.Close()
		}
		return nil, fmt.Errorf("创建 go-zero rest 服务失败: %w", err)
	}
	s.httpSrv = srv
	s.registerRoutes(srv)
	return s, nil
}

func (s *Server) registerRoutes(srv *rest.Server) {
	plain := []rest.Route{
		{Method: http.MethodGet, Path: "/api/v1/health", Handler: s.handleHealth},
		{Method: http.MethodGet, Path: "/api/v1/stats", Handler: s.handleStats},
		{Method: http.MethodPost, Path: "/api/v1/stats/visit", Handler: s.handleVisit},
		{Method: http.MethodGet, Path: "/api/v1/auth/:provider/login", Handler: s.handleLogin},
		{Method: http.MethodGet, Path: "/api/v1/auth/:provider/callback", Handler: s.handleCallback},
		{Method: http.MethodGet, Path: "/api/v1/auth/me", Handler: s.handleMe},
		{Method: http.MethodPost, Path: "/api/v1/auth/logout", Handler: s.handleLogout},
		{Method: http.MethodPost, Path: "/api/v1/auth/dev-login", Handler: s.handleDevLogin},
		{Method: http.MethodGet, Path: "/api/v1/auth/providers", Handler: s.handleAuthInfo},
		{Method: http.MethodGet, Path: "/api/v1/voices", Handler: s.handleListVoices},
		{Method: http.MethodPost, Path: "/api/v1/voices/clone", Handler: s.handleCloneVoice},
		{Method: http.MethodPost, Path: "/api/v1/synthesize", Handler: s.rateLimitMiddleware(s.handleSynthesize)},
		// OpenAI 兼容端点（AI 工具/OpenAI SDK 可直接调用，仅支持 wav）
		{Method: http.MethodPost, Path: "/v1/audio/speech", Handler: s.rateLimitMiddleware(s.handleOpenAISpeech)},
	}
	for _, route := range plain {
		srv.AddRoute(route)
	}
	// WebSocket 路由关闭 go-zero 的路由级超时（长连接）
	srv.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/v1/ws/synthesize",
		Handler: s.handleWS,
	}, rest.WithTimeout(0))
}

// staticOptions 在 WebDir 下存在 index.html 时启用静态资源托管与 SPA 回退。
// 单进程即可提供完整站点（生产可直接由 Nginx/Caddy 反代到本服务）。
func (s *Server) staticOptions() []rest.RunOption {
	dir := s.cfg.WebDir
	if dir == "" {
		return nil
	}
	indexPath := filepath.Join(dir, "index.html")
	indexHTML, err := os.ReadFile(indexPath)
	if err != nil {
		logx.Infof("未找到前端构建产物 %s，静态资源托管未启用", indexPath)
		return nil
	}
	return []rest.RunOption{
		rest.WithFileServer("/", http.Dir(dir)),
		rest.WithNotFoundHandler(spaFallback(indexHTML, dir)),
	}
}

// spaFallback 处理未命中静态文件与 API 路由的请求：/api 返回 JSON 404；
// /privacy、/terms 优先返回对应的静态 HTML（privacy.html / terms.html）；其余 GET/HEAD 回退到 index.html。
func spaFallback(indexHTML []byte, dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "接口不存在")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "资源不存在")
			return
		}
		if trimmed := strings.TrimSuffix(r.URL.Path, "/"); trimmed == "/privacy" || trimmed == "/terms" {
			if data, err := os.ReadFile(filepath.Join(dir, strings.TrimPrefix(trimmed, "/")+".html")); err == nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write(data)
				}
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Length", strconv.Itoa(len(indexHTML)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(indexHTML)
	})
}

// EnabledProviders 返回已配置凭据的 OAuth 登录提供方。
func (s *Server) EnabledProviders() []string { return s.providers.Enabled() }

// Start 启动服务并阻塞直到收到退出信号，随后释放资源。
func (s *Server) Start() {
	defer s.Close()
	s.httpSrv.Start()
}

// Stop 触发 go-zero 的优雅关闭监听（供测试或嵌入调用；生产进程由 SIGTERM/SIGINT 触发）。
func (s *Server) Stop() {
	http.DefaultClient.CloseIdleConnections()
	proc.Shutdown()
}

// Close 释放引擎、数据库等资源。
func (s *Server) Close() {
	if s.engine != nil {
		s.engine.Close()
	}
	if s.users != nil {
		_ = s.users.Close()
	}
	if s.stats != nil {
		_ = s.stats.Close()
	}
}
