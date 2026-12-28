package server

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/zeromicro/go-zero/core/logx"
	"google.golang.org/protobuf/proto"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
	"github.com/corecraft-io/neuvoices/internal/config"
)

type testEnv struct {
	t      *testing.T
	base   string
	wsBase string
	cfg    *config.Config
	srv    *Server
	done   chan struct{}
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnvWithConfig(t, nil)
}

func newTestEnvWithConfig(t *testing.T, configure func(*config.Config)) *testEnv {
	t.Helper()
	logx.Disable()

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	webDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(webDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte(`<div id="app"></div>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "assets", "app.js"), []byte(`console.log("ok")`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Name:   "neuvoices-test",
		Host:   "127.0.0.1",
		Port:   port,
		WebDir: webDir,
		Auth: config.AuthConfig{
			JwtSecret:       "test-secret",
			CookieName:      "nv_session",
			SessionTTLHours: 1,
			FrontendURL:     "http://localhost:5173",
			CallbackBaseURL: fmt.Sprintf("http://127.0.0.1:%d", port),
			DevLogin:        true,
			APIKey:          testAPIKey,
		},
		TTS: config.TTSConfig{
			ModelDir:        filepath.Join(filepath.Dir(root), "neutts-mini-1"),
			VoicesDir:       filepath.Join(root, "assets", "voices"),
			FrontendDataDir: filepath.Join(root, "assets", "neutts-data"),
			DataDir:         t.TempDir(),
			Threads:         2,
			NeuralEngine:    "off",
			MaxTextChars:    600,
			QueueSize:       4,
		},
	}
	if configure != nil {
		configure(cfg)
	}

	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.Start()
	}()

	env := &testEnv{
		t:      t,
		base:   fmt.Sprintf("http://127.0.0.1:%d", port),
		wsBase: fmt.Sprintf("ws://127.0.0.1:%d", port),
		cfg:    cfg,
		srv:    srv,
		done:   done,
	}
	t.Cleanup(func() {
		srv.Stop()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Log("warning: server did not stop in time")
		}
	})

	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, err := http.Get(env.base + "/api/v1/health")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server not ready: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return env
}

func (e *testEnv) do(method, path string, body []byte, cookie *http.Cookie) (int, http.Header, []byte) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.base+path, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func (e *testEnv) devLogin() *http.Cookie {
	e.t.Helper()
	code, hdr, raw := e.do(http.MethodPost, "/api/v1/auth/dev-login", []byte(`{"email":"dev@example.com","name":"Dev"}`), nil)
	if code != http.StatusOK {
		e.t.Fatalf("dev-login status=%d body=%s", code, raw)
	}
	for _, c := range (&http.Response{Header: hdr}).Cookies() {
		if c.Name == e.cfg.Auth.CookieName {
			return c
		}
	}
	e.t.Fatalf("dev-login 未返回会话 Cookie: %v", hdr)
	return nil
}

func (e *testEnv) dialWS(cookie *http.Cookie) (*websocket.Conn, *http.Response, error) {
	header := http.Header{}
	if cookie != nil {
		header.Set("Cookie", cookie.Name+"="+cookie.Value)
	}
	return websocket.DefaultDialer.Dial(e.wsBase+"/api/v1/ws/synthesize", header)
}

func sendWS(t *testing.T, conn *websocket.Conn, msg *pb.WsClientMessage) {
	t.Helper()
	raw, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, raw); err != nil {
		t.Fatalf("write ws: %v", err)
	}
}

func readWS(conn *websocket.Conn, timeout time.Duration) (*pb.WsServerMessage, error) {
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		return nil, err
	}
	var msg pb.WsServerMessage
	if err := proto.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	return &msg, nil
}

func TestHealthAndAuth(t *testing.T) {
	env := newTestEnv(t)

	code, _, raw := env.do(http.MethodGet, "/api/v1/health", nil, nil)
	if code != 200 || !strings.Contains(string(raw), `"engineReady":true`) {
		t.Fatalf("health=%d %s", code, raw)
	}

	// 未登录访问受保护资源
	if code, _, _ := env.do(http.MethodGet, "/api/v1/auth/me", nil, nil); code != 401 {
		t.Fatalf("me without cookie = %d, want 401", code)
	}
	if code, _, _ := env.do(http.MethodGet, "/api/v1/voices", nil, nil); code != 401 {
		t.Fatalf("voices without cookie = %d, want 401", code)
	}
	if _, resp, err := env.dialWS(nil); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("ws without cookie should be 401, got err=%v resp=%v", err, resp)
	}

	cookie := env.devLogin()
	code, _, raw = env.do(http.MethodGet, "/api/v1/auth/me", nil, cookie)
	if code != 200 || !strings.Contains(string(raw), `"dev@example.com"`) {
		t.Fatalf("me=%d %s", code, raw)
	}

	// 未配置 OAuth 凭据时返回 503 且提示未配置
	code, _, raw = env.do(http.MethodGet, "/api/v1/auth/google/login", nil, nil)
	if code != http.StatusServiceUnavailable || !strings.Contains(string(raw), "PROVIDER_NOT_CONFIGURED") {
		t.Fatalf("google login=%d %s", code, raw)
	}

	// 退出后会话失效
	code, hdr, _ := env.do(http.MethodPost, "/api/v1/auth/logout", nil, cookie)
	if code != 200 {
		t.Fatalf("logout=%d", code)
	}
	cleared := false
	for _, c := range (&http.Response{Header: hdr}).Cookies() {
		if c.Name == env.cfg.Auth.CookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("logout 未清除会话 Cookie")
	}
}

func TestVoicesAndWSStreaming(t *testing.T) {
	env := newTestEnv(t)
	cookie := env.devLogin()

	code, _, raw := env.do(http.MethodGet, "/api/v1/voices", nil, cookie)
	if code != 200 {
		t.Fatalf("voices=%d %s", code, raw)
	}
	var voicesResp pb.ListVoicesResponse
	if err := pbUnmarshal.Unmarshal(raw, &voicesResp); err != nil {
		t.Fatalf("unmarshal voices: %v (%s)", err, raw)
	}
	if len(voicesResp.Voices) != 22 || len(voicesResp.Languages) != 9 {
		t.Fatalf("voices=%d languages=%d, want 22/9", len(voicesResp.Voices), len(voicesResp.Languages))
	}

	conn, _, err := env.dialWS(cookie)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	seed := uint64(42)
	sendWS(t, conn, &pb.WsClientMessage{Payload: &pb.WsClientMessage_Start{Start: &pb.StartSynthesis{
		Text:     "Hello from the streaming WebSocket test, with enough words for several chunks.",
		Voice:    "amelia",
		Language: "en",
		Seed:     &seed,
	}}})

	var (
		started   bool
		done      bool
		chunks    int
		samples   int
		words     int
		firstErr  string
		startedAt = time.Now()
	)
	for {
		msg, err := readWS(conn, 10*time.Second)
		if err != nil {
			t.Fatalf("read ws: %v (started=%v chunks=%d done=%v err=%s)", err, started, chunks, done, firstErr)
		}
		switch p := msg.Payload.(type) {
		case *pb.WsServerMessage_Started:
			started = true
			if p.Started.SampleRate != 24000 {
				t.Fatalf("sample rate = %d", p.Started.SampleRate)
			}
		case *pb.WsServerMessage_Words:
			words += len(p.Words.Words)
		case *pb.WsServerMessage_Audio:
			if len(p.Audio.PcmF32Le)%4 != 0 {
				t.Fatalf("pcm length %d not multiple of 4", len(p.Audio.PcmF32Le))
			}
			chunks++
			samples += len(p.Audio.PcmF32Le) / 4
		case *pb.WsServerMessage_Done:
			done = true
			if p.Done.DurationSeconds < 0.5 || p.Done.CutShort {
				t.Fatalf("unexpected done: %+v", p.Done)
			}
		case *pb.WsServerMessage_Error:
			firstErr = p.Error.Code + ": " + p.Error.Message
		}
		if done || firstErr != "" {
			break
		}
	}
	if firstErr != "" {
		t.Fatalf("ws error: %s", firstErr)
	}
	if !started || !done || chunks < 2 || words < 5 || samples < 12000 {
		t.Fatalf("started=%v done=%v chunks=%d words=%d samples=%d", started, done, chunks, words, samples)
	}
	t.Logf("stream ok: chunks=%d words=%d duration=%.2fs elapsed=%.2fs", chunks, words, float64(samples)/24000, time.Since(startedAt).Seconds())

	// 未支持语种 → 错误帧
	sendWS(t, conn, &pb.WsClientMessage{Payload: &pb.WsClientMessage_Start{Start: &pb.StartSynthesis{
		Text: "hello", Voice: "amelia", Language: "xx",
	}}})
	msg, err := readWS(conn, 5*time.Second)
	if err != nil {
		t.Fatalf("read ws error frame: %v", err)
	}
	if e := msg.GetError(); e == nil || e.Code != "INVALID_ARGUMENT" {
		t.Fatalf("want INVALID_ARGUMENT, got %+v", msg)
	}

	// 文本超长 → TEXT_TOO_LONG
	sendWS(t, conn, &pb.WsClientMessage{Payload: &pb.WsClientMessage_Start{Start: &pb.StartSynthesis{
		Text: strings.Repeat("word ", 200), Voice: "amelia", Language: "en",
	}}})
	msg, err = readWS(conn, 5*time.Second)
	if err != nil {
		t.Fatalf("read ws error frame: %v", err)
	}
	if e := msg.GetError(); e == nil || e.Code != "TEXT_TOO_LONG" {
		t.Fatalf("want TEXT_TOO_LONG, got %+v", msg)
	}

	// 取消：长文本收到首块音频后 Cancel，之后不应收到 Done，且同一连接可继续新任务
	sendWS(t, conn, &pb.WsClientMessage{Payload: &pb.WsClientMessage_Start{Start: &pb.StartSynthesis{
		Text:     "This sentence will be cancelled after the first audio chunk arrives, while the rest of the words are still being generated.",
		Voice:    "amelia",
		Language: "en",
	}}})
	for {
		msg, err := readWS(conn, 10*time.Second)
		if err != nil {
			t.Fatalf("read before cancel: %v", err)
		}
		if _, ok := msg.Payload.(*pb.WsServerMessage_Audio); ok {
			break
		}
	}
	sendWS(t, conn, &pb.WsClientMessage{Payload: &pb.WsClientMessage_Cancel{Cancel: &pb.Cancel{}}})
	// gorilla/websocket 一旦读超时连接即失效，所以这里读到一个超时后关闭连接；
	// 之后用新连接验证引擎与队列已释放。
	deadline := time.Now().Add(1200 * time.Millisecond)
	for time.Now().Before(deadline) {
		msg, err := readWS(conn, time.Until(deadline))
		if err != nil {
			break // timeout = 不再有帧，符合预期
		}
		if _, ok := msg.Payload.(*pb.WsServerMessage_Done); ok {
			t.Fatal("取消后仍收到 Done")
		}
	}
	_ = conn.Close()

	conn2, _, err := env.dialWS(cookie)
	if err != nil {
		t.Fatalf("dial ws after cancel: %v", err)
	}
	defer conn2.Close()
	sendWS(t, conn2, &pb.WsClientMessage{Payload: &pb.WsClientMessage_Start{Start: &pb.StartSynthesis{
		Text: "Works again after cancel.", Voice: "amelia", Language: "en",
	}}})
	for {
		msg, err := readWS(conn2, 10*time.Second)
		if err != nil {
			t.Fatalf("read after cancel restart: %v", err)
		}
		if d := msg.GetDone(); d != nil && d.DurationSeconds > 0.2 {
			break
		}
		if e := msg.GetError(); e != nil {
			t.Fatalf("error after restart: %s", e.Message)
		}
	}
}

func TestCloneVoiceFlow(t *testing.T) {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	refPath := filepath.Join(filepath.Dir(root), "output", "clone_ref.wav")
	wavRaw, err := os.ReadFile(refPath)
	if err != nil {
		t.Skipf("参考录音不可用，跳过克隆测试: %v", err)
	}
	transcript := "The quick brown fox jumps over the lazy dog while the sun sets behind the quiet hills."

	env := newTestEnv(t)
	cookie := env.devLogin()

	payload, _ := json.Marshal(map[string]string{
		"name":       "my_clone",
		"language":   "en",
		"transcript": transcript,
		"audioWav":   base64.StdEncoding.EncodeToString(wavRaw),
	})
	code, _, raw := env.do(http.MethodPost, "/api/v1/voices/clone", payload, cookie)
	if code != 200 {
		t.Fatalf("clone=%d %s", code, raw)
	}
	resp := &pb.CloneVoiceResponse{}
	if err := pbUnmarshal.Unmarshal(raw, resp); err != nil {
		t.Fatalf("unmarshal clone resp: %v", err)
	}
	if resp.Voice == nil || resp.Voice.Name != "my_clone" || resp.Voice.Kind != "cloned" {
		t.Fatalf("unexpected voice: %+v", resp.Voice)
	}
	if len(resp.Warnings) == 0 {
		t.Log("warning: 未返回录音质量警告（可能因为参考录音无明显问题）")
	}

	// 重名 409
	code, _, raw = env.do(http.MethodPost, "/api/v1/voices/clone", payload, cookie)
	if code != http.StatusConflict || !strings.Contains(string(raw), "NAME_TAKEN") {
		t.Fatalf("duplicate clone=%d %s", code, raw)
	}

	// 列表中只含当前用户的克隆音色
	code, _, raw = env.do(http.MethodGet, "/api/v1/voices", nil, cookie)
	if code != 200 || !strings.Contains(string(raw), `"my_clone"`) {
		t.Fatalf("voices after clone=%d %s", code, raw)
	}
	other := env.devLogin()
	_ = other
	// 另一用户（不同邮箱）看不到 my_clone
	code, hdr, _ := env.do(http.MethodPost, "/api/v1/auth/dev-login", []byte(`{"email":"other@example.com","name":"Other"}`), nil)
	if code != 200 {
		t.Fatalf("other dev-login=%d", code)
	}
	var otherCookie *http.Cookie
	for _, c := range (&http.Response{Header: hdr}).Cookies() {
		if c.Name == env.cfg.Auth.CookieName {
			otherCookie = c
		}
	}
	code, _, raw = env.do(http.MethodGet, "/api/v1/voices", nil, otherCookie)
	if code != 200 || strings.Contains(string(raw), `"my_clone"`) {
		t.Fatalf("other user should not see my_clone: %d %s", code, raw)
	}

	// 用克隆音色流式合成
	conn, _, err := env.dialWS(cookie)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()
	sendWS(t, conn, &pb.WsClientMessage{Payload: &pb.WsClientMessage_Start{Start: &pb.StartSynthesis{
		Text: "This is my cloned voice speaking.", Voice: "my_clone", Language: "en",
	}}})
	var gotSamples int
	for {
		msg, err := readWS(conn, 15*time.Second)
		if err != nil {
			t.Fatalf("read ws clone: %v", err)
		}
		if a := msg.GetAudio(); a != nil {
			gotSamples += len(a.PcmF32Le) / 4
		}
		if e := msg.GetError(); e != nil {
			t.Fatalf("clone synth error: %s %s", e.Code, e.Message)
		}
		if msg.GetDone() != nil {
			break
		}
	}
	if gotSamples < 6000 {
		t.Fatalf("cloned synth too short: %d samples", gotSamples)
	}
}

func TestPCMFloatRoundTrip(t *testing.T) {
	in := []float32{0, 1, -1, 0.25}
	b := float32ToLEBytes(in)
	if len(b) != 16 {
		t.Fatalf("len=%d", len(b))
	}
	for i, v := range in {
		got := math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
		if got != v {
			t.Fatalf("sample %d: got %v want %v", i, got, v)
		}
	}
}
