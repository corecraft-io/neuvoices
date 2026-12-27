package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
	"github.com/corecraft-io/neuvoices/internal/pronounce"
	"github.com/corecraft-io/neuvoices/internal/tts"
)

const maxSynthBodyBytes = 1 << 20 // 同步合成请求体上限

type openAISpeechRequest struct {
	Model          string  `json:"model"`
	Input          string  `json:"input"`
	Voice          string  `json:"voice"`
	Language       string  `json:"language"`
	Seed           *uint64 `json:"seed"`
	ResponseFormat string  `json:"response_format"`
}

type synthHTTPError struct {
	status  int
	code    string
	message string
}

func (e *synthHTTPError) write(w http.ResponseWriter) {
	writeError(w, e.status, e.code, e.message)
}

// resolveSynthRequest 校验文本/语种/音色并解析出引擎请求；克隆音色按调用方归属隔离。
func (s *Server) resolveSynthRequest(c caller, text, voice, language string, seed *uint64) (tts.SynthRequest, *synthHTTPError) {
	text = strings.TrimSpace(text)
	if text == "" {
		return tts.SynthRequest{}, &synthHTTPError{http.StatusBadRequest, "INVALID_ARGUMENT", "文本不能为空"}
	}
	if n := utf8.RuneCountInString(text); n > s.cfg.TTS.MaxTextChars {
		return tts.SynthRequest{}, &synthHTTPError{http.StatusBadRequest, "TEXT_TOO_LONG",
			fmt.Sprintf("文本过长（%d 字符，上限 %d，约 30 秒），请分段后再生成", n, s.cfg.TTS.MaxTextChars)}
	}
	text = pronounce.Replace(text, s.cfg.TTS.Pronunciations)
	language = strings.TrimSpace(language)
	if language == "" {
		language = "en"
	}
	if !s.engine.SupportsLanguage(language) {
		return tts.SynthRequest{}, &synthHTTPError{http.StatusBadRequest, "INVALID_ARGUMENT", "不支持的语种: " + language}
	}

	engineVoice := ""
	if name := strings.TrimSpace(voice); name != "" {
		builtin, _ := s.store.BuiltinMap()
		if _, ok := builtin[name]; ok {
			engineVoice = name
		} else {
			cv, err := s.store.GetCloned(c.OwnerID, name)
			if err != nil || cv == nil {
				return tts.SynthRequest{}, &synthHTTPError{http.StatusBadRequest, "INVALID_ARGUMENT", "音色不存在: " + name}
			}
			engineVoice = clonedEngineKey(c.OwnerID, cv.Name)
			if err := s.engine.RegisterVoice(tts.VoiceSpec{
				Name:       engineVoice,
				Path:       s.store.AudioPath(c.OwnerID, cv.Name),
				Language:   cv.Language,
				Transcript: cv.Transcript,
			}); err != nil {
				return tts.SynthRequest{}, &synthHTTPError{http.StatusInternalServerError, "ENGINE_ERROR", "加载音色失败: " + err.Error()}
			}
		}
	}

	req := tts.SynthRequest{Text: text, Voice: engineVoice, Language: language}
	if seed != nil {
		req.Seed = *seed
		req.HasSeed = true
	}
	return req, nil
}

func synthResultError(err error) *synthHTTPError {
	code, msg := classifyEngineError(err)
	if code == "TEXT_TOO_LONG" || code == "INVALID_ARGUMENT" {
		return &synthHTTPError{http.StatusBadRequest, code, msg}
	}
	return &synthHTTPError{http.StatusInternalServerError, code, msg}
}

// synthesizeAndWrite 执行阻塞合成并以 audio/wav 返回（24kHz 单声道 16-bit PCM）。
func (s *Server) synthesizeAndWrite(w http.ResponseWriter, r *http.Request, c caller, text, voice, language string, seed *uint64) {
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "ENGINE_ERROR", s.engineUnavailableMsg())
		return
	}
	req, herr := s.resolveSynthRequest(c, text, voice, language, seed)
	if herr != nil {
		herr.write(w)
		return
	}
	if !s.queue.acquire() {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "BUSY", "当前生成繁忙，请稍后重试")
		return
	}
	defer s.queue.release()
	if r.Context().Err() != nil {
		return
	}

	res, err := s.engine.Synthesize(req)
	if err != nil {
		synthResultError(err).write(w)
		return
	}
	wav := tts.EncodeWAV16(res.PCM, res.SampleRate)
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Content-Length", strconv.Itoa(len(wav)))
	w.Header().Set("Content-Disposition", `inline; filename="neuvoices.wav"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Neuvoices-Sample-Rate", strconv.Itoa(res.SampleRate))
	w.Header().Set("X-Neuvoices-Duration", strconv.FormatFloat(res.DurationSeconds, 'f', 3, 64))
	w.Header().Set("X-Neuvoices-Seed", strconv.FormatUint(res.Seed, 10))
	w.Header().Set("X-Neuvoices-Words", strconv.Itoa(len(res.Words)))
	w.Header().Set("X-Neuvoices-Cut-Short", strconv.FormatBool(res.CutShort))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(wav)
}

// handleSynthesize：POST /api/v1/synthesize，请求体为 protojson 编码的 SynthesizeRequest。
func (s *Server) handleSynthesize(w http.ResponseWriter, r *http.Request) {
	c, ok := s.requireCaller(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxSynthBodyBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "读取请求体失败")
		return
	}
	if len(body) > maxSynthBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "请求体过大")
		return
	}
	req := &pb.SynthesizeRequest{}
	if err := pbUnmarshal.Unmarshal(body, req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "请求体解析失败: "+err.Error())
		return
	}
	s.synthesizeAndWrite(w, r, c, req.Text, req.Voice, req.Language, req.Seed)
}

// handleOpenAISpeech：POST /v1/audio/speech，OpenAI 兼容的同步语音合成端点（仅支持 wav）。
func (s *Server) handleOpenAISpeech(w http.ResponseWriter, r *http.Request) {
	c, ok := s.requireCaller(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxSynthBodyBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "读取请求体失败")
		return
	}
	if len(body) > maxSynthBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "请求体过大")
		return
	}
	req := openAISpeechRequest{}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "请求体解析失败: "+err.Error())
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.ResponseFormat)) {
	case "", "wav":
	default:
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "仅支持 response_format=wav")
		return
	}
	s.synthesizeAndWrite(w, r, c, req.Input, req.Voice, req.Language, req.Seed)
}
