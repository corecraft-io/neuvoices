package server

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/zeromicro/go-zero/core/logx"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
	"github.com/corecraft-io/neuvoices/internal/auth"
	"github.com/corecraft-io/neuvoices/internal/pronounce"
	"github.com/corecraft-io/neuvoices/internal/tts"
	"github.com/corecraft-io/neuvoices/internal/voice"
)

// synthQueue 限制排队与并发：容量 = QueueSize + 1（1 个在执行 + QueueSize 个在排队）。
type synthQueue struct {
	slots chan struct{}
}

func newSynthQueue(queueSize int) *synthQueue {
	if queueSize < 0 {
		queueSize = 0
	}
	return &synthQueue{slots: make(chan struct{}, queueSize+1)}
}

func (q *synthQueue) acquire() bool {
	select {
	case q.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (q *synthQueue) release() { <-q.slots }

func float32ToLEBytes(samples []float32) []byte {
	out := make([]byte, len(samples)*4)
	for i, v := range samples {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v))
	}
	return out
}

func classifyEngineError(err error) (code, message string) {
	switch {
	case errors.Is(err, tts.ErrUnsupportedLanguage):
		return "INVALID_ARGUMENT", err.Error()
	case errors.Is(err, tts.ErrUnknownVoice):
		return "INVALID_ARGUMENT", err.Error()
	case errors.Is(err, tts.ErrInvalidArg):
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "30 s") || strings.Contains(msg, "longer") || strings.Contains(msg, "too long") {
			return "TEXT_TOO_LONG", "文本过长（超过 30 秒上限），请分段后再生成"
		}
		return "INVALID_ARGUMENT", err.Error()
	case errors.Is(err, tts.ErrInvalidVoice):
		return "INVALID_ARGUMENT", err.Error()
	default:
		return "ENGINE_ERROR", err.Error()
	}
}

type wsSession struct {
	conn *websocket.Conn

	writeMu sync.Mutex
	mu      sync.Mutex
	cancel  context.CancelFunc
	running bool
	wg      sync.WaitGroup
}

// start 尝试开启一次合成；已有任务在跑时返回 false。
func (s *wsSession) start(parent context.Context) (context.Context, context.CancelFunc, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	s.running = true
	s.wg.Add(1)
	return ctx, cancel, true
}

func (s *wsSession) done() {
	s.mu.Lock()
	s.running = false
	s.cancel = nil
	s.mu.Unlock()
	s.wg.Done()
}

func (s *wsSession) cancelActive() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
}

func (s *wsSession) shutdown() {
	s.cancelActive()
	s.wg.Wait()
	_ = s.conn.Close()
}

func (s *wsSession) sendProto(msg *pb.WsServerMessage) error {
	data, err := proto.Marshal(msg)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return s.conn.WriteMessage(websocket.BinaryMessage, data)
}

func (s *wsSession) sendError(code, message string) {
	_ = s.sendProto(&pb.WsServerMessage{Payload: &pb.WsServerMessage_Error{Error: &pb.Error{Code: code, Message: message}}})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.tokens.UserIDFromRequest(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录")
		return
	}
	user, err := s.users.GetUser(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "登录已失效，请重新登录")
		return
	}
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "ENGINE_ERROR", s.engineUnavailableMsg())
		return
	}
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		logx.Errorf("websocket upgrade: %v", err)
		return
	}
	sess := &wsSession{conn: conn}
	defer sess.shutdown()

	for {
		mt, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if mt != websocket.BinaryMessage {
			continue
		}
		var msg pb.WsClientMessage
		if err := proto.Unmarshal(data, &msg); err != nil {
			sess.sendError("INVALID_ARGUMENT", "无法解析请求帧")
			continue
		}
		switch p := msg.Payload.(type) {
		case *pb.WsClientMessage_Start:
			if p.Start == nil {
				continue
			}
			ctx, cancel, started := sess.start(r.Context())
			if !started {
				sess.sendError("INVALID_ARGUMENT", "当前连接已有进行中的合成任务")
				continue
			}
			go func(start *pb.StartSynthesis, ctx context.Context, cancel context.CancelFunc) {
				defer cancel()
				defer sess.done()
				s.runSynthesis(ctx, sess, &user, start)
			}(p.Start, ctx, cancel)
		case *pb.WsClientMessage_Cancel:
			sess.cancelActive()
		}
	}
}

func (s *Server) runSynthesis(ctx context.Context, sess *wsSession, user *auth.User, start *pb.StartSynthesis) {
	release, rateRej := s.acquireSynthesis(caller{UserID: user.ID, OwnerID: user.ID})
	if rateRej != nil {
		sess.sendError(rateRej.code, rateRej.message)
		return
	}
	defer release()

	text := strings.TrimSpace(start.Text)
	if text == "" {
		sess.sendError("INVALID_ARGUMENT", "文本不能为空")
		return
	}
	if n := utf8.RuneCountInString(text); n > s.cfg.TTS.MaxTextChars {
		sess.sendError("TEXT_TOO_LONG", fmt.Sprintf("文本过长（%d 字符，上限 %d，约 30 秒），请分段后再生成", n, s.cfg.TTS.MaxTextChars))
		return
	}
	text = pronounce.Replace(text, s.cfg.TTS.Pronunciations)
	language := strings.TrimSpace(start.Language)
	if language == "" {
		language = "en"
	}
	if !s.engine.SupportsLanguage(language) {
		sess.sendError("INVALID_ARGUMENT", "不支持的语种: "+language)
		return
	}

	engineVoice := ""
	if name := strings.TrimSpace(start.Voice); name != "" {
		builtin, _ := s.store.BuiltinMap()
		if _, ok := builtin[name]; ok {
			engineVoice = name
		} else {
			cv, err := s.store.GetCloned(user.ID, name)
			if err != nil || cv == nil {
				sess.sendError("INVALID_ARGUMENT", "音色不存在: "+name)
				return
			}
			engineVoice = clonedEngineKey(user.ID, cv.Name)
			if err := s.engine.RegisterVoice(tts.VoiceSpec{
				Name:       engineVoice,
				Path:       s.store.AudioPath(user.ID, cv.Name),
				Language:   cv.Language,
				Transcript: cv.Transcript,
			}); err != nil {
				sess.sendError("ENGINE_ERROR", "加载音色失败: "+err.Error())
				return
			}
		}
	}

	if !s.queue.acquire() {
		sess.sendError("BUSY", "当前生成繁忙，请稍后重试")
		return
	}
	defer s.queue.release()
	if ctx.Err() != nil {
		return
	}

	if err := sess.sendProto(&pb.WsServerMessage{
		Payload: &pb.WsServerMessage_Started{Started: &pb.SessionStarted{
			SessionId:  auth.RandomToken(12),
			SampleRate: uint32(tts.SampleRate),
		}},
	}); err != nil {
		return
	}

	req := tts.SynthRequest{Text: text, Voice: engineVoice, Language: language}
	if start.Seed != nil {
		req.Seed = *start.Seed
		req.HasSeed = true
	}

	res, err := s.engine.SynthesizeStream(req, tts.StreamCallbacks{
		OnWords: func(words []tts.Word) error {
			if ctx.Err() != nil {
				return context.Canceled
			}
			pbWords := make([]*pb.Word, len(words))
			for i, w := range words {
				pbWords[i] = &pb.Word{Text: w.Text, Start: w.Start, End: w.End}
			}
			return sess.sendProto(&pb.WsServerMessage{
				Payload: &pb.WsServerMessage_Words{Words: &pb.WordTimings{Words: pbWords}},
			})
		},
		OnAudio: func(chunk []float32) error {
			if ctx.Err() != nil {
				return context.Canceled
			}
			return sess.sendProto(&pb.WsServerMessage{
				Payload: &pb.WsServerMessage_Audio{Audio: &pb.AudioChunk{PcmF32Le: float32ToLEBytes(chunk)}},
			})
		},
	})
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return // 客户端主动取消
		}
		// 连接写失败也走到这里；尽力发送错误帧（失败会被忽略）
		code, msg := classifyEngineError(err)
		sess.sendError(code, msg)
		return
	}
	if ctx.Err() != nil {
		return
	}
	_ = sess.sendProto(&pb.WsServerMessage{
		Payload: &pb.WsServerMessage_Done{Done: &pb.Done{
			DurationSeconds: res.DurationSeconds,
			CutShort:        res.CutShort,
		}},
	})
}

// 确保 voice 包被引用（音色常量用于上面逻辑）。
var _ = voice.KindBuiltin
