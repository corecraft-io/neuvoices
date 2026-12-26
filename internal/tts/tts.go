// Package tts 通过 cgo 直接封装 neuphonic/neutts 的 C 运行时（libneutts）。
// 支持整段合成、流式合成（音频块 + 词级时间戳）、取消与音色克隆。
package tts

/*
#cgo CFLAGS: -I${SRCDIR}/../../runtime/runtime/include
#cgo LDFLAGS: -L${SRCDIR}/../../native/lib -lneutts -Wl,-rpath,${SRCDIR}/../../native/lib
#include <stdlib.h>
#include "neutts.h"

extern int audio_trampoline(const float *samples, size_t n_samples, void *user);
extern void word_trampoline(int index, const char *text, double start_s, double end_s, void *user);

extern neutts_status neutts_stream_words_call(neutts_model *model, const neutts_voice *voice, const char *text,
                                              const char *language, uint64_t seed, uintptr_t ctx,
                                              neutts_audio **out_audio);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime/cgo"
	"sort"
	"strings"
	"sync"
	"unsafe"
)

const (
	SampleRate = 24000
)

var (
	ErrInvalidArg          = errors.New("tts: invalid argument")
	ErrNotFound            = errors.New("tts: file not found")
	ErrInvalidModel        = errors.New("tts: invalid model")
	ErrInvalidVoice        = errors.New("tts: invalid voice")
	ErrUnsupportedLanguage = errors.New("tts: unsupported language")
	ErrOutOfMemory         = errors.New("tts: out of memory")
	ErrInternal            = errors.New("tts: internal error")
	ErrUnknownVoice        = errors.New("tts: unknown voice")
	ErrTextTooLong         = errors.New("tts: text too long")
)

// SupportedLanguages 是 NeuTTS Mini 1 支持的语言代码（与权重无关的静态列表）。
var SupportedLanguages = []string{"en", "fr", "de", "es", "pt", "it", "ko", "zh", "ja"}

// Config 是 Engine 的启动配置。
type Config struct {
	ModelDir     string // 含 neutts-backbone-q8_0.gguf / neutts-decoder-q8_0.gguf 的目录
	VoicesDir    string // 内置音色目录（*.mtv + voices.json）
	DataDir      string // 文本前端数据目录（neutts-data，含 zh_g2p.bin 等）
	EncoderPath  string // 可选，默认 <ModelDir>/neutts-voice-encoder-q8_0.gguf
	Threads      int    // <=0 自动
	NeuralEngine string // background | wait | off
}

// VoiceSpec 描述一个可合成音色（内置或克隆）。
type VoiceSpec struct {
	Name       string `json:"name,omitempty"`
	Path       string `json:"path"`
	Language   string `json:"language"`
	Transcript string `json:"transcript"`
}

// Word 是模型返回的词级时间戳（读法形式：数字已展开，中文拼音，日文假名）。
type Word struct {
	Text  string  `json:"text"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// SynthRequest 是一次合成请求。
type SynthRequest struct {
	Text     string
	Voice    string // 空：该语言首个内置音色
	Language string // 空：en
	Seed     uint64
	HasSeed  bool
}

// SynthResult 是合成结果。
type SynthResult struct {
	PCM             []float32
	SampleRate      int
	Words           []Word
	DurationSeconds float64
	CutShort        bool
	Seed            uint64
}

// CloneRequest 是音色克隆请求。
type CloneRequest struct {
	Name         string
	Transcript   string
	Language     string
	Samples      []float32 // 单声道，[-1, 1]
	SampleRate   int
	OutPath      string // 输出 .mtv 路径
	EncoderPath  string // 可覆盖 Config.EncoderPath
	RegisterName string // 非空时同时在引擎内注册该音色名，便于立即使用
}

type voiceHandle struct {
	spec VoiceSpec
	h    *C.neutts_voice
}

// Engine 是进程内的推理引擎单例：模型只打开一次，调用串行化（模型句柄非并发安全）。
type Engine struct {
	cfg Config

	mu     sync.Mutex
	model  *C.neutts_model
	voices map[string]*voiceHandle
	specs  map[string]VoiceSpec
	closed bool
}

type voicesFileEntry struct {
	Language   string `json:"language"`
	Transcript string `json:"transcript"`
}

// Open 打开模型并加载内置音色元数据。
func Open(cfg Config) (*Engine, error) {
	backbone := filepath.Join(cfg.ModelDir, "neutts-backbone-q8_0.gguf")
	decoder := filepath.Join(cfg.ModelDir, "neutts-decoder-q8_0.gguf")
	for _, f := range []string{backbone, decoder} {
		if _, err := os.Stat(f); err != nil {
			return nil, fmt.Errorf("tts: 模型文件缺失 %s: %w", f, err)
		}
	}

	opts := C.neutts_options_default()
	opts.n_threads = C.int(cfg.Threads)
	ne := C.int(engineMode(cfg.NeuralEngine))
	opts.neural_engine = ne
	opts.telemetry = 0

	var dataDir *C.char
	if cfg.DataDir != "" {
		dataDir = C.CString(cfg.DataDir)
		defer C.free(unsafe.Pointer(dataDir))
		opts.data_dir = dataDir
	}

	cBackbone := C.CString(backbone)
	defer C.free(unsafe.Pointer(cBackbone))
	cDecoder := C.CString(decoder)
	defer C.free(unsafe.Pointer(cDecoder))

	var model *C.neutts_model
	if st := C.neutts_model_open(cBackbone, cDecoder, &opts, &model); st != C.NEUTTS_OK {
		return nil, statusError(st)
	}

	e := &Engine{
		cfg:    cfg,
		model:  model,
		voices: make(map[string]*voiceHandle),
		specs:  make(map[string]VoiceSpec),
	}
	e.loadBuiltinSpecs()
	return e, nil
}

func (e *Engine) loadBuiltinSpecs() {
	if e.cfg.VoicesDir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(e.cfg.VoicesDir, "voices.json"))
	if err != nil {
		return
	}
	var entries map[string]voicesFileEntry
	if json.Unmarshal(raw, &entries) != nil {
		return
	}
	for name, info := range entries {
		e.specs[name] = VoiceSpec{
			Name:       name,
			Path:       filepath.Join(e.cfg.VoicesDir, name+".mtv"),
			Language:   info.Language,
			Transcript: info.Transcript,
		}
	}
}

func engineMode(name string) int {
	switch name {
	case "wait":
		return int(C.NEUTTS_NEURAL_ENGINE_AT_OPEN)
	case "off":
		return int(C.NEUTTS_NEURAL_ENGINE_OFF)
	default:
		return int(C.NEUTTS_NEURAL_ENGINE_BACKGROUND)
	}
}

func statusError(st C.neutts_status) error {
	if st == C.NEUTTS_OK {
		return nil
	}
	msg := C.GoString(C.neutts_last_error())
	var base error
	switch st {
	case C.NEUTTS_ERR_INVALID_ARG:
		base = ErrInvalidArg
	case C.NEUTTS_ERR_NOT_FOUND:
		base = ErrNotFound
	case C.NEUTTS_ERR_INVALID_MODEL:
		base = ErrInvalidModel
	case C.NEUTTS_ERR_INVALID_VOICE:
		base = ErrInvalidVoice
	case C.NEUTTS_ERR_UNSUPPORTED_LANGUAGE:
		base = ErrUnsupportedLanguage
	case C.NEUTTS_ERR_OUT_OF_MEMORY:
		base = ErrOutOfMemory
	default:
		base = ErrInternal
	}
	if msg == "" {
		return base
	}
	return fmt.Errorf("%w: %s", base, msg)
}

// BaseLanguage 去掉地区后缀并小写：en-GB -> en。
func BaseLanguage(lang string) string {
	lang = strings.ReplaceAll(lang, "_", "-")
	if i := strings.Index(lang, "-"); i >= 0 {
		lang = lang[:i]
	}
	return strings.ToLower(lang)
}

// RegisterVoice 注册一个可合成音色（内置或克隆）；若同名旧音色已打开会先关闭。
func (e *Engine) RegisterVoice(spec VoiceSpec) error {
	if spec.Name == "" || spec.Path == "" {
		return fmt.Errorf("%w: 音色需要 name 与 path", ErrInvalidArg)
	}
	if _, err := os.Stat(spec.Path); err != nil {
		return fmt.Errorf("tts: 音色文件不存在 %s: %w", spec.Path, err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if old, ok := e.voices[spec.Name]; ok {
		C.neutts_voice_close(old.h)
		delete(e.voices, spec.Name)
	}
	e.specs[spec.Name] = spec
	return nil
}

// VoiceSpecs 返回已注册音色（内置 + 克隆），按名称排序。
func (e *Engine) VoiceSpecs() []VoiceSpec {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]VoiceSpec, 0, len(e.specs))
	for _, s := range e.specs {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// SupportsLanguage 判断模型是否支持该语言。
func (e *Engine) SupportsLanguage(lang string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.model == nil {
		return false
	}
	cLang := C.CString(lang)
	defer C.free(unsafe.Pointer(cLang))
	return C.neutts_supports_language(e.model, cLang) != 0
}

// Close 关闭已打开音色与模型。
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	for name, v := range e.voices {
		C.neutts_voice_close(v.h)
		delete(e.voices, name)
	}
	if e.model != nil {
		C.neutts_model_close(e.model)
		e.model = nil
	}
}

// 调用方必须持有 e.mu。
func (e *Engine) openVoiceLocked(name string) (*C.neutts_voice, error) {
	if e.closed || e.model == nil {
		return nil, errors.New("tts: engine closed")
	}
	if v, ok := e.voices[name]; ok {
		return v.h, nil
	}
	spec, ok := e.specs[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownVoice, name)
	}
	cPath := C.CString(spec.Path)
	defer C.free(unsafe.Pointer(cPath))
	cTranscript := C.CString(spec.Transcript)
	defer C.free(unsafe.Pointer(cTranscript))
	cLang := C.CString(spec.Language)
	defer C.free(unsafe.Pointer(cLang))
	var h *C.neutts_voice
	var warnings C.uint32_t
	if st := C.neutts_voice_open_ex(e.model, cPath, cTranscript, cLang, &h, &warnings); st != C.NEUTTS_OK {
		return nil, statusError(st)
	}
	e.voices[name] = &voiceHandle{spec: spec, h: h}
	return h, nil
}

// resolveLocked 校验语言并解析音色名（默认取该语言首个内置音色）。
func (e *Engine) resolveLocked(req SynthRequest) (voiceName, language string, err error) {
	language = req.Language
	if language == "" {
		language = "en"
	}
	cLang := C.CString(language)
	if C.neutts_supports_language(e.model, cLang) == 0 {
		C.free(unsafe.Pointer(cLang))
		return "", "", fmt.Errorf("%w: %s", ErrUnsupportedLanguage, language)
	}
	C.free(unsafe.Pointer(cLang))

	voiceName = req.Voice
	if voiceName == "" {
		base := BaseLanguage(language)
		names := make([]string, 0, len(e.specs))
		for n := range e.specs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if BaseLanguage(e.specs[n].Language) == base {
				voiceName = n
				break
			}
		}
		if voiceName == "" {
			return "", "", fmt.Errorf("%w: 语言 %s 没有默认音色", ErrUnknownVoice, language)
		}
	}
	if _, ok := e.specs[voiceName]; !ok {
		return "", "", fmt.Errorf("%w: %s", ErrUnknownVoice, voiceName)
	}
	return voiceName, language, nil
}

func resolveSeed(req SynthRequest) uint64 {
	if req.HasSeed {
		return req.Seed
	}
	return uint64(rand.Uint32())
}

// Synthesize 整段合成并返回 PCM、词时间戳与截断标记。
func (e *Engine) Synthesize(req SynthRequest) (*SynthResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.model == nil {
		return nil, errors.New("tts: engine closed")
	}
	if strings.TrimSpace(req.Text) == "" {
		return nil, fmt.Errorf("%w: text 为空", ErrInvalidArg)
	}
	voiceName, language, err := e.resolveLocked(req)
	if err != nil {
		return nil, err
	}
	voice, err := e.openVoiceLocked(voiceName)
	if err != nil {
		return nil, err
	}

	seed := resolveSeed(req)
	cText := C.CString(req.Text)
	defer C.free(unsafe.Pointer(cText))
	cLang := C.CString(language)
	defer C.free(unsafe.Pointer(cLang))

	var audio *C.neutts_audio
	if st := C.neutts_synthesize(e.model, voice, cText, cLang, C.uint64_t(seed), &audio); st != C.NEUTTS_OK {
		return nil, statusError(st)
	}
	defer C.neutts_audio_free(audio)

	return e.audioResultLocked(audio, seed)
}

func (e *Engine) audioResultLocked(audio *C.neutts_audio, seed uint64) (*SynthResult, error) {
	var n C.size_t
	samplesPtr := C.neutts_audio_samples(audio, &n)
	res := &SynthResult{
		SampleRate: SampleRate,
		Seed:       seed,
		CutShort:   C.neutts_audio_cut_short(audio) != 0,
	}
	if n > 0 {
		src := unsafe.Slice((*float32)(unsafe.Pointer(samplesPtr)), int(n))
		res.PCM = make([]float32, int(n))
		copy(res.PCM, src)
	}
	res.DurationSeconds = float64(len(res.PCM)) / float64(SampleRate)

	wordCount := int(C.neutts_audio_word_count(audio))
	res.Words = make([]Word, 0, wordCount)
	for i := 0; i < wordCount; i++ {
		var text *C.char
		var start, end C.double
		if st := C.neutts_audio_word(audio, C.int(i), &text, &start, &end); st != C.NEUTTS_OK {
			return nil, statusError(st)
		}
		s := float64(start)
		if s < 0 {
			s = 0
		}
		res.Words = append(res.Words, Word{Text: C.GoString(text), Start: s, End: float64(end)})
	}
	return res, nil
}

type streamState struct {
	onWords func([]Word) error
	onAudio func([]float32) error

	pending  []Word
	words    []Word
	samples  int
	err      error
	stopping bool
}

//export goOnAudio
// 注意 C 回调语义：返回 0 表示停止生成，非 0 表示继续（见 neutts.h: "Return 0 to stop"）。
func goOnAudio(samples *C.float, n C.size_t, ctx C.uintptr_t) C.int {
	st, ok := cgo.Handle(ctx).Value().(*streamState)
	if !ok || st == nil {
		return 0
	}
	if st.err != nil {
		return 0
	}
	if len(st.pending) > 0 {
		batch := st.pending
		st.pending = nil
		st.words = append(st.words, batch...)
		if err := st.onWords(batch); err != nil {
			st.err = err
			return 0
		}
	}
	chunk := make([]float32, int(n))
	if n > 0 {
		copy(chunk, unsafe.Slice((*float32)(unsafe.Pointer(samples)), int(n)))
	}
	st.samples += int(n)
	if err := st.onAudio(chunk); err != nil {
		st.err = err
		return 0
	}
	return 1
}

//export goOnWord
func goOnWord(index C.int, text *C.char, start C.double, end C.double, ctx C.uintptr_t) {
	st, ok := cgo.Handle(ctx).Value().(*streamState)
	if !ok || st == nil || st.err != nil {
		return
	}
	s := float64(start)
	if s < 0 {
		s = 0
	}
	st.pending = append(st.pending, Word{Text: C.GoString(text), Start: s, End: float64(end)})
}

// StreamCallbacks 是流式合成的回调：onWords 在该批词确定后调用，onAudio 在音频块到达时调用。
// 回调返回非 nil 错误会中止生成（内部映射为取消/错误）。
type StreamCallbacks struct {
	OnWords func([]Word) error
	OnAudio func([]float32) error
}

// SynthesizeStream 流式合成：每个音频块到达即回调（回调内应尽快返回/交给缓冲通道）。
func (e *Engine) SynthesizeStream(req SynthRequest, cb StreamCallbacks) (*SynthResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.model == nil {
		return nil, errors.New("tts: engine closed")
	}
	if strings.TrimSpace(req.Text) == "" {
		return nil, fmt.Errorf("%w: text 为空", ErrInvalidArg)
	}
	voiceName, language, err := e.resolveLocked(req)
	if err != nil {
		return nil, err
	}
	voice, err := e.openVoiceLocked(voiceName)
	if err != nil {
		return nil, err
	}

	seed := resolveSeed(req)
	st := &streamState{onWords: cb.OnWords, onAudio: cb.OnAudio}
	if st.onWords == nil {
		st.onWords = func([]Word) error { return nil }
	}
	if st.onAudio == nil {
		st.onAudio = func([]float32) error { return nil }
	}

	handle := cgo.NewHandle(st)
	defer handle.Delete()

	cText := C.CString(req.Text)
	defer C.free(unsafe.Pointer(cText))
	cLang := C.CString(language)
	defer C.free(unsafe.Pointer(cLang))

	var audio *C.neutts_audio
	status := C.neutts_stream_words_call(e.model, voice, cText, cLang, C.uint64_t(seed), C.uintptr_t(handle), &audio)
	if st.err != nil {
		if audio != nil {
			C.neutts_audio_free(audio)
		}
		return nil, st.err
	}
	if status != C.NEUTTS_OK {
		if audio != nil {
			C.neutts_audio_free(audio)
		}
		return nil, statusError(status)
	}
	if audio == nil {
		return nil, ErrInternal
	}
	defer C.neutts_audio_free(audio)

	// 流结束后可能还有未投递的词。
	if len(st.pending) > 0 {
		batch := st.pending
		st.pending = nil
		st.words = append(st.words, batch...)
		if err := st.onWords(batch); err != nil {
			return nil, err
		}
	}

	res := &SynthResult{
		SampleRate:      SampleRate,
		Seed:            seed,
		Words:           st.words,
		DurationSeconds: float64(st.samples) / float64(SampleRate),
		CutShort:        C.neutts_audio_cut_short(audio) != 0,
	}
	return res, nil
}

// CloneVoice 从参考录音创建 .mtv 音色文件；返回警告位掩码（NEUTTS_VOICE_WARN_* 语义，见 voice_warnings.go）。
func (e *Engine) CloneVoice(req CloneRequest) (uint32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.model == nil {
		return 0, errors.New("tts: engine closed")
	}
	if len(req.Samples) == 0 {
		return 0, fmt.Errorf("%w: 参考录音为空", ErrInvalidArg)
	}
	language := req.Language
	if language == "" {
		language = "en"
	}
	cLang := C.CString(language)
	if C.neutts_supports_language(e.model, cLang) == 0 {
		C.free(unsafe.Pointer(cLang))
		return 0, fmt.Errorf("%w: %s", ErrUnsupportedLanguage, language)
	}
	defer C.free(unsafe.Pointer(cLang))

	encoder := req.EncoderPath
	if encoder == "" {
		encoder = e.cfg.EncoderPath
	}
	if encoder == "" {
		encoder = filepath.Join(e.cfg.ModelDir, "neutts-voice-encoder-q8_0.gguf")
	}
	if _, err := os.Stat(encoder); err != nil {
		return 0, fmt.Errorf("tts: 缺少 voice encoder %s: %w", encoder, err)
	}
	if req.OutPath == "" {
		return 0, fmt.Errorf("%w: 缺少 OutPath", ErrInvalidArg)
	}
	if err := os.MkdirAll(filepath.Dir(req.OutPath), 0o755); err != nil {
		return 0, err
	}

	cEncoder := C.CString(encoder)
	defer C.free(unsafe.Pointer(cEncoder))
	cTranscript := C.CString(req.Transcript)
	defer C.free(unsafe.Pointer(cTranscript))
	cOut := C.CString(req.OutPath)
	defer C.free(unsafe.Pointer(cOut))

	var warnings C.uint32_t
	const maxChunk = 1 << 30
	_ = maxChunk
	st := C.neutts_voice_create_ex(
		e.model,
		cEncoder,
		(*C.float)(unsafe.Pointer(&req.Samples[0])),
		C.size_t(len(req.Samples)),
		C.int(req.SampleRate),
		cTranscript,
		cLang,
		cOut,
		&warnings,
	)
	if st != C.NEUTTS_OK {
		return 0, statusError(st)
	}

	name := req.RegisterName
	if name == "" {
		name = req.Name
	}
	if name != "" {
		if old, ok := e.voices[name]; ok {
			C.neutts_voice_close(old.h)
			delete(e.voices, name)
		}
		e.specs[name] = VoiceSpec{Name: name, Path: req.OutPath, Language: language, Transcript: req.Transcript}
	}
	return uint32(warnings), nil
}

// 编译期兜底：确保 C.size_t 转换路径被引用（无实际作用）。
var _ = C.size_t(0)
