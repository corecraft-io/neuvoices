package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/corecraft-io/neuvoices/internal/config"
)

func TestUpsertOAuthUser(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	u1, err := store.UpsertOAuthUser(ctx, "github", "100", "A@Example.com", "Alice", "https://avatar/1")
	if err != nil {
		t.Fatal(err)
	}
	if u1.ID == "" || u1.Email != "a@example.com" || u1.Name != "Alice" {
		t.Fatalf("unexpected user: %+v", u1)
	}

	// 同一 provider 身份重复登录：复用用户并刷新资料
	u2, err := store.UpsertOAuthUser(ctx, "github", "100", "a@example.com", "Alice2", "https://avatar/2")
	if err != nil {
		t.Fatal(err)
	}
	if u2.ID != u1.ID || u2.Name != "Alice2" || u2.AvatarURL != "https://avatar/2" {
		t.Fatalf("expected same user refreshed, got %+v vs %+v", u1, u2)
	}

	// 不同 provider 相同邮箱：关联到同一用户
	u3, err := store.UpsertOAuthUser(ctx, "google", "g-1", "a@example.com", "Alice G", "")
	if err != nil {
		t.Fatal(err)
	}
	if u3.ID != u1.ID {
		t.Fatalf("expected email link to same user, got %s vs %s", u3.ID, u1.ID)
	}

	// 新邮箱：新用户
	u4, err := store.UpsertOAuthUser(ctx, "google", "g-2", "b@example.com", "Bob", "")
	if err != nil {
		t.Fatal(err)
	}
	if u4.ID == u1.ID {
		t.Fatal("expected new user for new email")
	}

	var users, identities int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM oauth_identities`).Scan(&identities); err != nil {
		t.Fatal(err)
	}
	if users != 2 || identities != 3 {
		t.Fatalf("users=%d identities=%d, want 2/3", users, identities)
	}

	// 空邮箱拒绝
	if _, err := store.UpsertOAuthUser(ctx, "github", "101", " ", "NoEmail", ""); err == nil {
		t.Fatal("expected error for empty email")
	}

	// 查询
	got, err := store.GetUser(ctx, u1.ID)
	if err != nil || got.Email != "a@example.com" {
		t.Fatalf("GetUser: %+v, %v", got, err)
	}
	if _, err := store.GetUser(ctx, "missing"); err != ErrUserNotFound {
		t.Fatalf("want ErrUserNotFound, got %v", err)
	}
}

func TestSessionManager(t *testing.T) {
	m := NewManager(config.AuthConfig{
		JwtSecret:       "secret",
		CookieName:      "nv_session",
		SessionTTLHours: 1,
		FrontendURL:     "http://localhost:5173",
		DevLogin:        false,
	})
	if m.Secure() {
		t.Fatal("http frontend should not set Secure cookie")
	}

	tok, err := m.Issue("user-1")
	if err != nil {
		t.Fatal(err)
	}
	uid, err := m.Parse(tok)
	if err != nil || uid != "user-1" {
		t.Fatalf("Parse: uid=%q err=%v", uid, err)
	}
	if _, err := m.Parse(tok + "x"); err == nil {
		t.Fatal("tampered token should fail")
	}

	// Cookie 读写
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	m.SetCookie(rec, tok)
	resp := rec.Result()
	if len(resp.Cookies()) != 1 {
		t.Fatalf("want 1 cookie, got %d", len(resp.Cookies()))
	}
	c := resp.Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Name != "nv_session" {
		t.Fatalf("unexpected cookie: %+v", c)
	}
	req.AddCookie(c)
	if uid, ok := m.UserIDFromRequest(req); !ok || uid != "user-1" {
		t.Fatalf("UserIDFromRequest: %q %v", uid, ok)
	}

	// 清除 Cookie
	rec2 := httptest.NewRecorder()
	m.ClearCookie(rec2)
	cleared := rec2.Result().Cookies()[0]
	if cleared.MaxAge >= 0 {
		t.Fatalf("clear cookie maxAge=%d", cleared.MaxAge)
	}

	// 过期令牌
	expired := NewManager(config.AuthConfig{JwtSecret: "secret", CookieName: "x", SessionTTLHours: -1, FrontendURL: "http://localhost"})
	bad, err := expired.Issue("u")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if _, err := m.Parse(bad); err == nil {
		t.Fatal("expired token should fail")
	}
}

func TestStateRoundTrip(t *testing.T) {
	p := StatePayload{State: "s1", Verifier: "v1", Provider: "google", Redirect: "/studio?x=1"}
	got, err := DecodeState(EncodeState(p))
	if err != nil {
		t.Fatal(err)
	}
	if got != p {
		t.Fatalf("got %+v want %+v", got, p)
	}
	if _, err := DecodeState("not-base64!!"); err == nil {
		t.Fatal("expected decode error")
	}
}
