package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"golang.org/x/oauth2"

	"github.com/corecraft-io/neuvoices/internal/config"
)

// ExternalUser 是第三方账号返回的用户资料。
type ExternalUser struct {
	ProviderUserID string
	Email          string
	Name           string
	AvatarURL      string
}

// Provider 是一个 OAuth2 登录提供方。
type Provider interface {
	Name() string
	AuthCodeURL(state, verifier string) string
	Exchange(ctx context.Context, code, verifier string) (*ExternalUser, error)
}

// Registry 持有已配置凭据的提供方。
type Registry struct {
	providers map[string]Provider
}

// NewRegistry 按配置创建提供方（未配置凭据的不会注册）。
func NewRegistry(cfg config.AuthConfig) *Registry {
	reg := &Registry{providers: map[string]Provider{}}
	if cfg.ProviderEnabled("google") {
		reg.providers["google"] = newGoogleProvider(cfg)
	}
	if cfg.ProviderEnabled("github") {
		reg.providers["github"] = newGitHubProvider(cfg)
	}
	return reg
}

func (r *Registry) Get(name string) (Provider, bool) {
	p, ok := r.providers[name]
	return p, ok
}

// Enabled 返回已配置提供方名称。
func (r *Registry) Enabled() []string {
	out := make([]string, 0, len(r.providers))
	for name := range r.providers {
		out = append(out, name)
	}
	return out
}

// StatePayload 是保存在短期 Cookie 中的 OAuth 状态。
type StatePayload struct {
	State    string `json:"s"`
	Verifier string `json:"v"`
	Provider string `json:"p"`
	Redirect string `json:"r"`
}

// EncodeState 编码 state Cookie 值。
func EncodeState(p StatePayload) string {
	raw, _ := json.Marshal(p)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DecodeState 解码 state Cookie 值。
func DecodeState(raw string) (StatePayload, error) {
	var p StatePayload
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	return p, nil
}

// RandomToken 生成随机 base64url 字符串。
func RandomToken(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// ---------- Google ----------

type googleProvider struct {
	cfg oauth2.Config
}

func newGoogleProvider(cfg config.AuthConfig) *googleProvider {
	return &googleProvider{cfg: oauth2.Config{
		ClientID:     cfg.Providers.Google.ClientID,
		ClientSecret: cfg.Providers.Google.ClientSecret,
		RedirectURL:  cfg.CallbackBaseURL + "/api/v1/auth/google/callback",
		Scopes:       []string{"openid", "email", "profile"},
		Endpoint: oauth2.Endpoint{
			AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL: "https://oauth2.googleapis.com/token",
		},
	}}
}

func (p *googleProvider) Name() string { return "google" }

func (p *googleProvider) AuthCodeURL(state, verifier string) string {
	return p.cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.AccessTypeOnline)
}

func (p *googleProvider) Exchange(ctx context.Context, code, verifier string) (*ExternalUser, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tok, err := p.cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("google token exchange: %w", err)
	}
	var info struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := httpGetJSON(ctx, "https://openidconnect.googleapis.com/v1/userinfo", tok.AccessToken, &info); err != nil {
		return nil, fmt.Errorf("google userinfo: %w", err)
	}
	if info.Email == "" || !info.EmailVerified {
		return nil, fmt.Errorf("google 账号邮箱为空或未验证")
	}
	return &ExternalUser{
		ProviderUserID: info.Sub,
		Email:          info.Email,
		Name:           info.Name,
		AvatarURL:      info.Picture,
	}, nil
}

// ---------- GitHub ----------

type gitHubProvider struct {
	cfg oauth2.Config
}

func newGitHubProvider(cfg config.AuthConfig) *gitHubProvider {
	return &gitHubProvider{cfg: oauth2.Config{
		ClientID:     cfg.Providers.GitHub.ClientID,
		ClientSecret: cfg.Providers.GitHub.ClientSecret,
		RedirectURL:  cfg.CallbackBaseURL + "/api/v1/auth/github/callback",
		Scopes:       []string{"read:user", "user:email"},
		Endpoint: oauth2.Endpoint{
			AuthURL:  "https://github.com/login/oauth/authorize",
			TokenURL: "https://github.com/login/oauth/access_token",
		},
	}}
}

func (p *gitHubProvider) Name() string { return "github" }

func (p *gitHubProvider) AuthCodeURL(state, verifier string) string {
	return p.cfg.AuthCodeURL(state)
}

func (p *gitHubProvider) Exchange(ctx context.Context, code, verifier string) (*ExternalUser, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tok, err := p.cfg.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("github token exchange: %w", err)
	}
	var info struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
		Email     string `json:"email"`
	}
	if err := httpGetJSON(ctx, "https://api.github.com/user", tok.AccessToken, &info); err != nil {
		return nil, fmt.Errorf("github user: %w", err)
	}
	email := info.Email
	if email == "" {
		var emails []struct {
			Email    string `json:"email"`
			Primary  bool   `json:"primary"`
			Verified bool   `json:"verified"`
		}
		if err := httpGetJSON(ctx, "https://api.github.com/user/emails", tok.AccessToken, &emails); err != nil {
			return nil, fmt.Errorf("github user emails: %w", err)
		}
		for _, e := range emails {
			if e.Primary && e.Verified {
				email = e.Email
				break
			}
		}
		if email == "" {
			for _, e := range emails {
				if e.Verified {
					email = e.Email
					break
				}
			}
		}
	}
	if email == "" {
		email = info.Login + "@users.noreply.github.com"
	}
	name := info.Name
	if name == "" {
		name = info.Login
	}
	return &ExternalUser{
		ProviderUserID: fmt.Sprintf("%d", info.ID),
		Email:          email,
		Name:           name,
		AvatarURL:      info.AvatarURL,
	}, nil
}

func httpGetJSON(ctx context.Context, url, bearer string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "neuvoices")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return json.Unmarshal(body, out)
}
