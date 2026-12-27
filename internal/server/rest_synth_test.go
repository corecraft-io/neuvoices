package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const testAPIKey = "test-api-key"

func (e *testEnv) doHeader(method, path string, body []byte, header, value string) (int, http.Header, []byte) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.base+path, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if header != "" {
		req.Header.Set(header, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func TestRESTSynthesizeWithAPIKey(t *testing.T) {
	env := newTestEnv(t)

	// /api/v1/synthesize（protojson 请求，X-API-Key 鉴权）
	status, hdr, raw := env.doHeader(http.MethodPost, "/api/v1/synthesize",
		[]byte(`{"text":"你好，欢迎使用本地语音服务。","language":"zh","seed":"42"}`), "X-API-Key", testAPIKey)
	if status != 200 {
		t.Fatalf("synthesize=%d %s", status, raw)
	}
	if hdr.Get("Content-Type") != "audio/wav" || len(raw) < 44 || string(raw[:4]) != "RIFF" {
		t.Fatalf("unexpected wav response: ct=%q len=%d", hdr.Get("Content-Type"), len(raw))
	}
	if hdr.Get("X-Neuvoices-Sample-Rate") != "24000" {
		t.Fatalf("sample rate header=%q", hdr.Get("X-Neuvoices-Sample-Rate"))
	}
	dur, err := strconv.ParseFloat(hdr.Get("X-Neuvoices-Duration"), 64)
	if err != nil || dur <= 0.5 {
		t.Fatalf("duration header=%q err=%v", hdr.Get("X-Neuvoices-Duration"), err)
	}

	// OpenAI 兼容端点（Bearer API Key）
	status, hdr, raw = env.doHeader(http.MethodPost, "/v1/audio/speech",
		[]byte(`{"model":"tts-1","input":"Hello from the local API.","language":"en","response_format":"wav"}`),
		"Authorization", "Bearer "+testAPIKey)
	if status != 200 || hdr.Get("Content-Type") != "audio/wav" || string(raw[:4]) != "RIFF" {
		t.Fatalf("openai speech=%d ct=%q", status, hdr.Get("Content-Type"))
	}

	// 不支持的 response_format
	status, _, raw = env.doHeader(http.MethodPost, "/v1/audio/speech",
		[]byte(`{"input":"hi","response_format":"mp3"}`), "X-API-Key", testAPIKey)
	if status != 400 || !strings.Contains(string(raw), "INVALID_ARGUMENT") {
		t.Fatalf("bad format=%d %s", status, raw)
	}

	// 未鉴权 / 错误 API Key
	status, _, _ = env.doHeader(http.MethodPost, "/v1/audio/speech", []byte(`{"input":"hi"}`), "", "")
	if status != 401 {
		t.Fatalf("no auth=%d", status)
	}
	status, _, raw = env.doHeader(http.MethodPost, "/api/v1/synthesize", []byte(`{"text":"hi"}`), "X-API-Key", "wrong")
	if status != 401 || !strings.Contains(string(raw), "UNAUTHENTICATED") {
		t.Fatalf("wrong key=%d %s", status, raw)
	}

	// 超长文本
	longBody, _ := json.Marshal(map[string]any{"text": strings.Repeat("字", 601), "language": "zh"})
	status, _, raw = env.doHeader(http.MethodPost, "/api/v1/synthesize", longBody, "X-API-Key", testAPIKey)
	if status != 400 || !strings.Contains(string(raw), "TEXT_TOO_LONG") {
		t.Fatalf("long text=%d %s", status, raw)
	}

	// 不支持的语种
	status, _, raw = env.doHeader(http.MethodPost, "/v1/audio/speech",
		[]byte(`{"input":"hi","language":"xx"}`), "X-API-Key", testAPIKey)
	if status != 400 || !strings.Contains(string(raw), "INVALID_ARGUMENT") {
		t.Fatalf("bad language=%d %s", status, raw)
	}

	// API Key 可列出内置音色
	status, _, raw = env.doHeader(http.MethodGet, "/api/v1/voices", nil, "X-API-Key", testAPIKey)
	if status != 200 || !strings.Contains(string(raw), `"kind":"builtin"`) {
		t.Fatalf("voices with api key=%d %s", status, raw)
	}

	// API Key 克隆音色归属 local，并可用该音色合成
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	wavRaw, err := os.ReadFile(filepath.Join(filepath.Dir(root), "output", "clone_ref.wav"))
	if err != nil {
		t.Skipf("参考录音不可用，跳过 API Key 克隆部分: %v", err)
	}
	cloneBody, _ := json.Marshal(map[string]string{
		"name":       "local_clone",
		"language":   "en",
		"transcript": "The quick brown fox jumps over the lazy dog while the sun sets behind the quiet hills.",
		"audioWav":   base64.StdEncoding.EncodeToString(wavRaw),
	})
	status, _, raw = env.doHeader(http.MethodPost, "/api/v1/voices/clone", cloneBody, "X-API-Key", testAPIKey)
	if status != 200 || !strings.Contains(string(raw), `"ownerId":"local"`) {
		t.Fatalf("api clone=%d %s", status, raw)
	}
	status, hdr, raw = env.doHeader(http.MethodPost, "/api/v1/synthesize",
		[]byte(`{"text":"This is my local cloned voice.","voice":"local_clone","language":"en"}`), "X-API-Key", testAPIKey)
	if status != 200 || len(raw) < 44 || string(raw[:4]) != "RIFF" {
		t.Fatalf("synth with local clone=%d %s", status, raw)
	}
}
