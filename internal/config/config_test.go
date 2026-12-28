package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadExpandsEnvAndDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "neuvoices.yaml")
	content := `
Name: demo
Auth:
  JwtSecret: ${TEST_NV_SECRET}
  Providers:
    google:
      ClientID: ${TEST_NV_GOOGLE_ID}
TTS:
  ModelDir: /tmp/models
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_NV_SECRET", "s3cret")
	t.Setenv("TEST_NV_GOOGLE_ID", "gid")

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.JwtSecret != "s3cret" {
		t.Fatalf("jwt secret=%q", cfg.Auth.JwtSecret)
	}
	if cfg.Auth.Providers.Google.ClientID != "gid" || cfg.Auth.Providers.Google.ClientSecret != "" {
		t.Fatalf("google provider=%+v", cfg.Auth.Providers.Google)
	}
	// google 缺 secret 应视为未就绪
	if cfg.Auth.ProviderEnabled("google") {
		t.Fatal("google should be disabled when secret missing")
	}
	if cfg.Port != 8888 || cfg.Host != "127.0.0.1" || cfg.TTS.MaxTextChars != 600 || cfg.TTS.QueueSize != 4 {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
	if cfg.WebDir != "./web/dist" {
		t.Fatalf("webdir default=%q", cfg.WebDir)
	}
	if cfg.TTS.ModelDir != "/tmp/models" || cfg.TTS.VoicesDir != "./assets/voices" {
		t.Fatalf("tts config: %+v", cfg.TTS)
	}
	if cfg.Auth.SessionTTLHours != 168 || cfg.Auth.CookieName != "nv_session" {
		t.Fatalf("auth defaults: %+v", cfg.Auth)
	}
	if cfg.Auth.Secure() {
		t.Fatal("http frontend should not be secure cookie")
	}
}

func TestLoadPronunciationsAndEnvOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	content := `
Auth:
  JwtSecret: s
TTS:
  Pronunciations:
    "A股": "诶股"
    "B股": "币股"
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NEUVOICES_PRONUNCIATIONS", `{"B股":"必股","H股":"艾尺股"}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TTS.Pronunciations["A股"] != "诶股" ||
		cfg.TTS.Pronunciations["B股"] != "必股" ||
		cfg.TTS.Pronunciations["H股"] != "艾尺股" {
		t.Fatalf("pronunciations=%v", cfg.TTS.Pronunciations)
	}
}

func TestLoadInvalidPronunciations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(path, []byte("Auth:\n  JwtSecret: s\nTTS:\n  Pronunciations:\n    \"A股\": \"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected error for empty pronunciation value")
	}

	path2 := filepath.Join(t.TempDir(), "c2.yaml")
	if err := os.WriteFile(path2, []byte("Auth:\n  JwtSecret: s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NEUVOICES_PRONUNCIATIONS", `{"A股":`)
	if _, err := Load(path2); err == nil {
		t.Fatal("expected error for invalid env json")
	}
}

func TestLoadRateLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	content := `
Auth:
  JwtSecret: s
RateLimit:
  RequestsPerMinute: 30
  MaxConcurrentPerUser: 2
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RateLimit.RequestsPerMinute != 30 || cfg.RateLimit.Burst != 30 || cfg.RateLimit.MaxConcurrentPerUser != 2 {
		t.Fatalf("rate limit=%+v, want Burst defaulted to RequestsPerMinute", cfg.RateLimit)
	}

	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("Auth:\n  JwtSecret: s\nRateLimit:\n  RequestsPerMinute: -1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad); err == nil {
		t.Fatal("negative RequestsPerMinute should fail validation")
	}
}

func TestLoadRequiresJwtSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(path, []byte("Name: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected error when JwtSecret empty")
	}
}
