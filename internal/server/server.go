// Package server 是 neuvoices 的 HTTP/WebSocket 服务：基于 go-zero rest，
// 所有接口消息由 proto/neuvoices/v1 定义（REST 用 protojson，WS 用 protobuf 二进制帧）。
package server

import (
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"

	"github.com/gorilla/websocket"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/proc"
	"github.com/zeromicro/go-zero/rest"

	"github.com/corecraft-io/neuvoices/internal/auth"
	"github.com/corecraft-io/neuvoices/internal/config"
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
	tokens    *auth.Manager
	providers *auth.Registry
	queue     *synthQueue
	upgrader  websocket.Upgrader
	httpSrv   *rest.Server
}

// New 装配依赖并注册路由；模型打开失败不会中断启动（health 会报告 engineReady=false）。
func New(cfg *config.Config) (*Server, error) {
	users, err := auth.OpenStore(filepath.Join(cfg.TTS.DataDir, "neuvoices.db"))
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 失败: %w", err)
	}

	s := &Server{
		cfg:       cfg,
		store:     voice.NewStore(cfg.TTS.VoicesDir, cfg.TTS.DataDir),
		users:     users,
		tokens:    auth.NewManager(cfg.Auth),
		providers: auth.NewRegistry(cfg.Auth),
		queue:     newSynthQueue(cfg.TTS.QueueSize),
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
	srv, err := rest.NewServer(rc)
	if err != nil {
		users.Close()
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
		{Method: http.MethodGet, Path: "/api/v1/auth/:provider/login", Handler: s.handleLogin},
		{Method: http.MethodGet, Path: "/api/v1/auth/:provider/callback", Handler: s.handleCallback},
		{Method: http.MethodGet, Path: "/api/v1/auth/me", Handler: s.handleMe},
		{Method: http.MethodPost, Path: "/api/v1/auth/logout", Handler: s.handleLogout},
		{Method: http.MethodPost, Path: "/api/v1/auth/dev-login", Handler: s.handleDevLogin},
		{Method: http.MethodGet, Path: "/api/v1/auth/providers", Handler: s.handleAuthInfo},
		{Method: http.MethodGet, Path: "/api/v1/voices", Handler: s.handleListVoices},
		{Method: http.MethodPost, Path: "/api/v1/voices/clone", Handler: s.handleCloneVoice},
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
}
