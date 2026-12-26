package server

import (
	"crypto/subtle"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
	"github.com/corecraft-io/neuvoices/internal/auth"
)

const stateCookieName = "nv_oauth_state"

// safeRedirect 限制登录后跳转只能是站内路径。
func safeRedirect(p string) string {
	if p == "" || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") ||
		strings.ContainsAny(p, "\r\n") || len(p) > 512 {
		return "/studio"
	}
	return p
}

func (s *Server) setStateCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookieName,
		Value:    value,
		Path:     "/api/v1/auth",
		HttpOnly: true,
		Secure:   s.tokens.Secure(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	providerName := pathvar.Vars(r)["provider"]
	provider, ok := s.providers.Get(providerName)
	if !ok {
		if providerName == "google" || providerName == "github" {
			writeError(w, http.StatusServiceUnavailable, "PROVIDER_NOT_CONFIGURED",
				fmt.Sprintf("%s 登录未配置：请设置对应的 ClientID / ClientSecret 环境变量", providerName))
			return
		}
		writeError(w, http.StatusNotFound, "UNKNOWN_PROVIDER", "不支持的登录方式")
		return
	}
	payload := auth.StatePayload{
		State:    auth.RandomToken(16),
		Verifier: auth.RandomToken(32),
		Provider: providerName,
		Redirect: safeRedirect(r.URL.Query().Get("redirect")),
	}
	s.setStateCookie(w, auth.EncodeState(payload), 300)
	http.Redirect(w, r, provider.AuthCodeURL(payload.State, payload.Verifier), http.StatusFound)
}

func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	providerName := pathvar.Vars(r)["provider"]
	fail := func(reason string) {
		http.Redirect(w, r, s.cfg.Auth.FrontendURL+"/login?error="+url.QueryEscape(reason), http.StatusFound)
	}
	cookie, err := r.Cookie(stateCookieName)
	s.setStateCookie(w, "", -1)
	if err != nil {
		fail("state_missing")
		return
	}
	payload, err := auth.DecodeState(cookie.Value)
	if err != nil || payload.Provider != providerName {
		fail("state_invalid")
		return
	}
	q := r.URL.Query()
	if q.Get("error") != "" {
		fail("oauth_denied")
		return
	}
	gotState := q.Get("state")
	if gotState == "" || subtle.ConstantTimeCompare([]byte(gotState), []byte(payload.State)) != 1 {
		fail("state_mismatch")
		return
	}
	code := q.Get("code")
	if code == "" {
		fail("code_missing")
		return
	}
	provider, ok := s.providers.Get(providerName)
	if !ok {
		fail("provider_unavailable")
		return
	}
	ext, err := provider.Exchange(r.Context(), code, payload.Verifier)
	if err != nil {
		logx.Errorf("oauth %s 换取用户信息失败: %v", providerName, err)
		fail("oauth_failed")
		return
	}
	user, err := s.users.UpsertOAuthUser(r.Context(), providerName, ext.ProviderUserID, ext.Email, ext.Name, ext.AvatarURL)
	if err != nil {
		logx.Errorf("oauth %s 保存用户失败: %v", providerName, err)
		fail("user_failed")
		return
	}
	token, err := s.tokens.Issue(user.ID)
	if err != nil {
		logx.Errorf("签发会话失败: %v", err)
		fail("session_failed")
		return
	}
	s.tokens.SetCookie(w, token)
	http.Redirect(w, r, s.cfg.Auth.FrontendURL+safeRedirect(payload.Redirect), http.StatusFound)
}

func (s *Server) handleAuthInfo(w http.ResponseWriter, r *http.Request) {
	enabled := s.providers.Enabled()
	sort.Strings(enabled)
	writeProto(w, http.StatusOK, &pb.AuthInfoResponse{
		EnabledProviders: enabled,
		DevLogin:         s.cfg.Auth.DevLogin,
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	writeProto(w, http.StatusOK, userToPB(user))
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.tokens.ClearCookie(w)
	writeProto(w, http.StatusOK, &pb.LogoutResponse{})
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) handleDevLogin(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Auth.DevLogin {
		writeError(w, http.StatusForbidden, "DEV_LOGIN_DISABLED", "本地开发登录未开启（需 Auth.DevLogin=true 且仅本机可访问）")
		return
	}
	if !isLoopbackRemote(r.RemoteAddr) {
		writeError(w, http.StatusForbidden, "DEV_LOGIN_LOCAL_ONLY", "本地开发登录仅允许本机访问")
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	req := &pb.DevLoginRequest{}
	if len(strings.TrimSpace(string(body))) > 0 {
		if err := pbUnmarshal.Unmarshal(body, req); err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "请求体解析失败: "+err.Error())
			return
		}
	}
	email := strings.TrimSpace(req.Email)
	if email == "" {
		email = "dev@neuvoices.local"
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Dev User"
	}
	user, err := s.users.UpsertOAuthUser(r.Context(), "dev", email, email, name, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "创建本地用户失败: "+err.Error())
		return
	}
	token, err := s.tokens.Issue(user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "签发会话失败")
		return
	}
	s.tokens.SetCookie(w, token)
	logx.Infof("dev-login: %s (%s) at %s", user.Email, user.ID, time.Now().Format(time.RFC3339))
	writeProto(w, http.StatusOK, userToPB(&user))
}
