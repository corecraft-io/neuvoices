package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticServingAndSPAFallback(t *testing.T) {
	env := newTestEnv(t)

	// 前端路由回退到 index.html
	status, hdr, body := env.do("GET", "/studio", nil, nil)
	if status != 200 {
		t.Fatalf("GET /studio status=%d body=%s", status, body)
	}
	if !strings.Contains(string(body), `<div id="app"></div>`) {
		t.Fatalf("GET /studio body=%q", body)
	}
	if ct := hdr.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("GET /studio content-type=%q", ct)
	}

	// 已存在的静态资源直接返回
	status, _, body = env.do("GET", "/assets/app.js", nil, nil)
	if status != 200 || string(body) != `console.log("ok")` {
		t.Fatalf("GET /assets/app.js status=%d body=%q", status, body)
	}

	// 法律静态页：/privacy、/privacy.html 返回静态 HTML，而不是 SPA 入口
	if err := os.WriteFile(filepath.Join(env.cfg.WebDir, "privacy.html"), []byte(`<h1>Privacy</h1>`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/privacy", "/privacy.html"} {
		status, hdr, body = env.do("GET", p, nil, nil)
		if status != 200 || !strings.Contains(string(body), "Privacy") || !strings.Contains(hdr.Get("Content-Type"), "text/html") {
			t.Fatalf("GET %s status=%d ct=%q body=%q", p, status, hdr.Get("Content-Type"), body)
		}
	}

	// 未匹配的 API 路径返回 JSON 404，而不是回退到前端页面
	status, hdr, body = env.do("GET", "/api/v1/not-exist", nil, nil)
	if status != 404 {
		t.Fatalf("GET /api/v1/not-exist status=%d body=%s", status, body)
	}
	if ct := hdr.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("unknown api content-type=%q", ct)
	}
	if !strings.Contains(string(body), `"NOT_FOUND"`) {
		t.Fatalf("unknown api body=%s", body)
	}
}
