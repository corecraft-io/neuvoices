package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
	"github.com/corecraft-io/neuvoices/internal/tts"
	"github.com/corecraft-io/neuvoices/internal/voice"
)

const (
	maxCloneBodyBytes = 8 << 20 // JSON 请求体（含 base64）
	maxAudioBytes     = 5 << 20 // 原始 wav 字节上限
	minRefSeconds     = 3.0
	maxRefSeconds     = 20.0
)

// clonedEngineKey：引擎内音色名全局唯一，按用户隔离克隆音色（u:<userId>:<name>）。
func clonedEngineKey(userID, name string) string {
	return "u:" + userID + ":" + name
}

func (s *Server) engineUnavailableMsg() string {
	if s.engineErr != nil {
		return "推理引擎未就绪: " + s.engineErr.Error()
	}
	return "推理引擎未就绪"
}

func (s *Server) handleListVoices(w http.ResponseWriter, r *http.Request) {
	c, ok := s.requireCaller(w, r)
	if !ok {
		return
	}
	builtin, err := s.store.BuiltinList()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "读取内置音色失败: "+err.Error())
		return
	}
	cloned, err := s.store.ListCloned(c.OwnerID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "读取克隆音色失败: "+err.Error())
		return
	}
	resp := &pb.ListVoicesResponse{Languages: tts.SupportedLanguages}
	for _, b := range builtin {
		resp.Voices = append(resp.Voices, &pb.Voice{
			Name:       b.Name,
			Language:   b.Language,
			Kind:       voice.KindBuiltin,
			Transcript: b.Transcript,
		})
	}
	for _, c := range cloned {
		resp.Voices = append(resp.Voices, &pb.Voice{
			Name:       c.Name,
			Language:   c.Language,
			Kind:       c.Kind,
			Transcript: c.Transcript,
			OwnerId:    c.OwnerID,
			CreatedAt:  c.CreatedAt,
		})
	}
	writeProto(w, http.StatusOK, resp)
}

func (s *Server) handleCloneVoice(w http.ResponseWriter, r *http.Request) {
	c, ok := s.requireCaller(w, r)
	if !ok {
		return
	}
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "ENGINE_ERROR", s.engineUnavailableMsg())
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxCloneBodyBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "读取请求体失败")
		return
	}
	if len(body) > maxCloneBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "请求体过大（参考录音上限 5MB）")
		return
	}
	req := &pb.CloneVoiceRequest{}
	if err := pbUnmarshal.Unmarshal(body, req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "请求体解析失败: "+err.Error())
		return
	}

	name := strings.TrimSpace(req.Name)
	if err := voice.ValidateName(name); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
		return
	}
	builtin, err := s.store.BuiltinMap()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "读取内置音色失败")
		return
	}
	if _, exists := builtin[name]; exists {
		writeError(w, http.StatusConflict, "NAME_TAKEN", fmt.Sprintf("音色名 %q 与内置音色重名，请换一个名称", name))
		return
	}
	if existing, _ := s.store.GetCloned(c.OwnerID, name); existing != nil {
		writeError(w, http.StatusConflict, "NAME_TAKEN", fmt.Sprintf("你已有名为 %q 的音色，请换一个名称", name))
		return
	}

	language := strings.TrimSpace(req.Language)
	if language == "" {
		language = "en"
	}
	if !s.engine.SupportsLanguage(language) {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "不支持的语种: "+language)
		return
	}

	transcript := strings.TrimSpace(req.Transcript)
	if transcript == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "请填写参考录音的完整文字稿")
		return
	}
	if utf8.RuneCountInString(transcript) > 2000 {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "文字稿过长（上限 2000 字符）")
		return
	}

	if len(req.AudioWav) == 0 {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "请上传参考录音 wav 文件")
		return
	}
	if len(req.AudioWav) > maxAudioBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "参考录音过大（上限 5MB）")
		return
	}

	samples, rate, err := tts.DecodeWAV(req.AudioWav)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "解析参考录音失败: "+err.Error())
		return
	}
	duration := float64(len(samples)) / float64(rate)
	if duration < minRefSeconds {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT",
			fmt.Sprintf("参考录音过短（%.1f 秒）：需至少 3 秒，建议 5~8 秒", duration))
		return
	}
	if duration > maxRefSeconds {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT",
			fmt.Sprintf("参考录音过长（%.1f 秒）：最多 20 秒，建议 5~8 秒", duration))
		return
	}

	outPath := s.store.AudioPath(c.OwnerID, name)
	warnings, err := s.engine.CloneVoice(tts.CloneRequest{
		Name:         name,
		Transcript:   transcript,
		Language:     language,
		Samples:      samples,
		SampleRate:   rate,
		OutPath:      outPath,
		RegisterName: clonedEngineKey(c.OwnerID, name),
	})
	if err != nil {
		switch {
		case errors.Is(err, tts.ErrInvalidArg):
			writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "参考录音不被接受: "+err.Error())
		case errors.Is(err, tts.ErrUnsupportedLanguage):
			writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
		case errors.Is(err, tts.ErrNotFound):
			writeError(w, http.StatusServiceUnavailable, "ENGINE_ERROR", "缺少 voice encoder: "+err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "ENGINE_ERROR", "克隆失败: "+err.Error())
		}
		return
	}

	createdAt := time.Now().UTC().Format(time.RFC3339)
	if err := s.store.SaveCloned(voice.Cloned{
		Name:       name,
		Language:   language,
		Transcript: transcript,
		OwnerID:    c.OwnerID,
		CreatedAt:  createdAt,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "保存音色元数据失败: "+err.Error())
		return
	}

	writeProto(w, http.StatusOK, &pb.CloneVoiceResponse{
		Voice: &pb.Voice{
			Name:       name,
			Language:   language,
			Kind:       voice.KindCloned,
			Transcript: transcript,
			OwnerId:    c.OwnerID,
			CreatedAt:  createdAt,
		},
		Warnings: tts.WarningMessages(warnings),
	})
}
