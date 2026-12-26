package tts

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testEngine(t *testing.T) *Engine {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	modelDir := os.Getenv("NEUVOICES_MODEL_DIR")
	if modelDir == "" {
		modelDir = filepath.Join(filepath.Dir(root), "neutts-mini-1")
	}
	eng, err := Open(Config{
		ModelDir:     modelDir,
		VoicesDir:    filepath.Join(root, "assets", "voices"),
		DataDir:      filepath.Join(root, "assets", "neutts-data"),
		Threads:      2,
		NeuralEngine: "off",
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(eng.Close)
	return eng
}

func TestEngineOpenAndVoices(t *testing.T) {
	eng := testEngine(t)
	specs := eng.VoiceSpecs()
	if len(specs) < 22 {
		t.Fatalf("want >=22 builtin voices, got %d", len(specs))
	}
	if !eng.SupportsLanguage("zh") {
		t.Fatal("zh should be supported")
	}
	if eng.SupportsLanguage("xx") {
		t.Fatal("xx should not be supported")
	}
}

func TestSynthesize(t *testing.T) {
	eng := testEngine(t)
	res, err := eng.Synthesize(SynthRequest{Text: "Hello from Go cgo.", Voice: "amelia", Language: "en", Seed: 42, HasSeed: true})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if len(res.PCM) == 0 || res.DurationSeconds < 0.5 {
		t.Fatalf("unexpected audio: samples=%d dur=%.2f", len(res.PCM), res.DurationSeconds)
	}
	if len(res.Words) < 3 {
		t.Fatalf("want >=3 words, got %d", len(res.Words))
	}
	if res.SampleRate != 24000 {
		t.Fatalf("sample rate = %d", res.SampleRate)
	}

	// 未指定音色时按语言取默认
	if _, err := eng.Synthesize(SynthRequest{Text: "你好，世界。", Language: "zh"}); err != nil {
		t.Fatalf("zh synth: %v", err)
	}
	if _, err := eng.Synthesize(SynthRequest{Text: "hello", Language: "xx"}); !errors.Is(err, ErrUnsupportedLanguage) {
		t.Fatalf("want ErrUnsupportedLanguage, got %v", err)
	}
	if _, err := eng.Synthesize(SynthRequest{Text: "hello", Voice: "nobody"}); !errors.Is(err, ErrUnknownVoice) {
		t.Fatalf("want ErrUnknownVoice, got %v", err)
	}
}

func TestSynthesizeStream(t *testing.T) {
	eng := testEngine(t)
	var chunks int
	var samples int
	var words []Word
	res, err := eng.SynthesizeStream(
		SynthRequest{Text: "Streaming output arrives in several pieces.", Voice: "amelia", Language: "en"},
		StreamCallbacks{
			OnWords: func(ws []Word) error { words = append(words, ws...); return nil },
			OnAudio: func(c []float32) error { chunks++; samples += len(c); return nil },
		},
	)
	if err != nil {
		t.Fatalf("SynthesizeStream: %v", err)
	}
	if chunks < 2 {
		t.Fatalf("want multiple chunks, got %d", chunks)
	}
	if samples < 12000 {
		t.Fatalf("want >0.5s audio, got %d samples", samples)
	}
	if len(res.Words) < 4 || len(words) < 4 {
		t.Fatalf("want words from callback and result, got cb=%d res=%d", len(words), len(res.Words))
	}
	if res.DurationSeconds <= 0.5 {
		t.Fatalf("unexpected duration %.2f", res.DurationSeconds)
	}
}

func TestStreamCancel(t *testing.T) {
	eng := testEngine(t)
	stop := errors.New("canceled by caller")
	var chunks int
	_, err := eng.SynthesizeStream(
		SynthRequest{Text: "This sentence should be stopped after the first chunk.", Voice: "amelia"},
		StreamCallbacks{
			OnAudio: func(c []float32) error {
				chunks++
				if chunks == 1 {
					return stop
				}
				return nil
			},
		},
	)
	if !errors.Is(err, stop) {
		t.Fatalf("want stop error, got %v", err)
	}
	if chunks != 1 {
		t.Fatalf("want generation stopped after first chunk, got %d chunks", chunks)
	}
}

func TestCloneVoice(t *testing.T) {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	refPath := filepath.Join(filepath.Dir(root), "output", "clone_ref.wav")
	raw, err := os.ReadFile(refPath)
	if err != nil {
		t.Skipf("参考录音不可用，跳过克隆测试: %v", err)
	}
	samples, rate, err := DecodeWAV(raw)
	if err != nil {
		t.Fatalf("DecodeWAV: %v", err)
	}
	transcript := "The quick brown fox jumps over the lazy dog while the sun sets behind the quiet hills."
	eng := testEngine(t)
	out := filepath.Join(t.TempDir(), "cloned.mtv")
	eng.cfg.EncoderPath = filepath.Join(filepath.Dir(root), "neutts-mini-1", "neutts-voice-encoder-q8_0.gguf")
	warnings, err := eng.CloneVoice(CloneRequest{
		Name:         "cloned",
		Transcript:   transcript,
		Language:     "en",
		Samples:      samples,
		SampleRate:   rate,
		OutPath:      out,
		RegisterName: "cloned",
	})
	if err != nil {
		t.Fatalf("CloneVoice: %v", err)
	}
	_ = warnings
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("mtv not written: %v", err)
	}
	res, err := eng.Synthesize(SynthRequest{Text: "Cloned voice speaking.", Voice: "cloned"})
	if err != nil {
		t.Fatalf("synth with cloned voice: %v", err)
	}
	if len(res.PCM) < 6000 {
		t.Fatalf("too short audio: %d", len(res.PCM))
	}
}

func TestDecodeEncodeWAVRoundTrip(t *testing.T) {
	in := []float32{0, 0.5, -0.5, 1, -1}
	raw := EncodeWAV16(in, 24000)
	out, rate, err := DecodeWAV(raw)
	if err != nil {
		t.Fatalf("DecodeWAV: %v", err)
	}
	if rate != 24000 || len(out) != len(in) {
		t.Fatalf("rate=%d len=%d", rate, len(out))
	}
	for i := range in {
		if diff := out[i] - in[i]; diff > 0.001 || diff < -0.001 {
			t.Fatalf("sample %d: got %f want %f", i, out[i], in[i])
		}
	}
}
