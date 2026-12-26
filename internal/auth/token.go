package auth

import (
	"errors"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/corecraft-io/neuvoices/internal/config"
)

// Manager 负责会话 JWT 的签发/校验与 HttpOnly Cookie 读写。
type Manager struct {
	secret     []byte
	ttl        time.Duration
	secure     bool
	CookieName string
}

func NewManager(cfg config.AuthConfig) *Manager {
	return &Manager{
		secret:     []byte(cfg.JwtSecret),
		ttl:        time.Duration(cfg.SessionTTLHours) * time.Hour,
		secure:     cfg.Secure(),
		CookieName: cfg.CookieName,
	}
}

// Secure 返回 Cookie 是否带 Secure 标记。
func (m *Manager) Secure() bool { return m.secure }

// Issue 为用户签发 JWT 会话令牌。
func (m *Manager) Issue(userID string) (string, error) {
	now := time.Now()
	claims := jwt.RegisteredClaims{
		Subject:   userID,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(m.ttl)),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secret)
}

// Parse 校验令牌并返回用户 ID。
func (m *Manager) Parse(tokenStr string) (string, error) {
	claims := &jwt.RegisteredClaims{}
	tok, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return m.secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil || !tok.Valid || claims.Subject == "" {
		return "", errors.New("invalid session token")
	}
	return claims.Subject, nil
}

// SetCookie 写入会话 Cookie（HttpOnly, SameSite=Lax）。
func (m *Manager) SetCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     m.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(m.ttl.Seconds()),
		Expires:  time.Now().Add(m.ttl),
	})
}

// ClearCookie 清除会话 Cookie。
func (m *Manager) ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     m.CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
	})
}

// UserIDFromRequest 从请求 Cookie 解析会话用户 ID。
func (m *Manager) UserIDFromRequest(r *http.Request) (string, bool) {
	c, err := r.Cookie(m.CookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	id, err := m.Parse(c.Value)
	if err != nil {
		return "", false
	}
	return id, true
}
