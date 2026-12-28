package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
	"github.com/corecraft-io/neuvoices/internal/config"
)

func TestRESTRateLimitMiddleware(t *testing.T) {
	env := newTestEnvWithConfig(t, func(c *config.Config) {
		c.RateLimit = config.RateLimitConfig{RequestsPerMinute: 1, Burst: 1}
	})
	body := []byte(`{"text":"你好","language":"zh","seed":"42"}`)

	status, _, raw := env.doHeader(http.MethodPost, "/api/v1/synthesize", body, "X-API-Key", testAPIKey)
	if status != 200 {
		t.Fatalf("first request=%d %s", status, raw)
	}
	status, hdr, raw := env.doHeader(http.MethodPost, "/api/v1/synthesize", body, "X-API-Key", testAPIKey)
	if status != 429 || !strings.Contains(string(raw), "RATE_LIMITED") {
		t.Fatalf("second request=%d %s, want 429 RATE_LIMITED", status, raw)
	}
	if hdr.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header on rate limited response")
	}

	// 未认证请求仍由内层处理器返回 401，而不是被限流逻辑吞掉
	status, _, raw = env.doHeader(http.MethodPost, "/api/v1/synthesize", body, "", "")
	if status != 401 || !strings.Contains(string(raw), "UNAUTHENTICATED") {
		t.Fatalf("unauthenticated=%d %s, want 401", status, raw)
	}
}

func TestRESTConcurrentLimit(t *testing.T) {
	env := newTestEnvWithConfig(t, func(c *config.Config) {
		c.RateLimit = config.RateLimitConfig{MaxConcurrentPerUser: 1}
	})
	body := []byte(`{"text":"你好","language":"zh","seed":"42"}`)

	release, rej := env.srv.limiter.AcquireTask(callerKey(caller{OwnerID: "local", APIKey: true}))
	if rej != nil {
		t.Fatalf("pre-acquire: %+v", rej)
	}
	status, _, raw := env.doHeader(http.MethodPost, "/api/v1/synthesize", body, "X-API-Key", testAPIKey)
	if status != 429 || !strings.Contains(string(raw), "TOO_MANY_CONCURRENT") {
		t.Fatalf("concurrent request=%d %s, want 429 TOO_MANY_CONCURRENT", status, raw)
	}
	release()

	status, _, raw = env.doHeader(http.MethodPost, "/api/v1/synthesize", body, "X-API-Key", testAPIKey)
	if status != 200 {
		t.Fatalf("after release=%d %s, want 200", status, raw)
	}
}

func TestWSRateLimitPerUser(t *testing.T) {
	env := newTestEnvWithConfig(t, func(c *config.Config) {
		c.RateLimit = config.RateLimitConfig{RequestsPerMinute: 1, Burst: 1}
	})
	cookie := env.devLogin()
	conn, _, err := env.dialWS(cookie)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	start := func() {
		sendWS(t, conn, &pb.WsClientMessage{Payload: &pb.WsClientMessage_Start{Start: &pb.StartSynthesis{
			Text: "你好", Voice: "hao", Language: "zh",
		}}})
	}
	start()
	for {
		msg, err := readWS(conn, 10*time.Second)
		if err != nil {
			t.Fatalf("read first task: %v", err)
		}
		if e := msg.GetError(); e != nil {
			t.Fatalf("first task unexpected error: %s %s", e.Code, e.Message)
		}
		if msg.GetDone() != nil {
			break
		}
	}

	start()
	msg, err := readWS(conn, 5*time.Second)
	if err != nil {
		t.Fatalf("read rate limited frame: %v", err)
	}
	if e := msg.GetError(); e == nil || e.Code != "RATE_LIMITED" {
		t.Fatalf("want RATE_LIMITED error frame, got %+v", msg)
	}
}
