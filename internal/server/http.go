package server

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/zeromicro/go-zero/core/logx"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
	"github.com/corecraft-io/neuvoices/internal/auth"
	"github.com/corecraft-io/neuvoices/internal/voice"
)

var (
	pbMarshal   = protojson.MarshalOptions{}
	pbUnmarshal = protojson.UnmarshalOptions{DiscardUnknown: true}
)

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// writeProto 以 protojson 输出响应。
func writeProto(w http.ResponseWriter, status int, m proto.Message) {
	b, err := pbMarshal.Marshal(m)
	if err != nil {
		logx.Errorf("marshal proto response: %v", err)
		http.Error(w, `{"code":"INTERNAL","message":"响应序列化失败"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

// writeError 输出统一错误结构。
func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(apiError{Code: code, Message: message})
}

// requireUser 校验会话 Cookie 并加载用户。
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	uid, ok := s.tokens.UserIDFromRequest(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录")
		return nil, false
	}
	u, err := s.users.GetUser(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "登录已失效，请重新登录")
		return nil, false
	}
	return &u, true
}

// caller 表示一次请求的调用身份：Cookie 登录用户，或本地 API Key。
type caller struct {
	UserID  string // Cookie 登录用户 ID；API Key 调用为空
	OwnerID string // 克隆音色归属：用户 ID，或 API Key 对应的 local
	APIKey  bool
}

func apiKeyFromRequest(r *http.Request) string {
	if k := strings.TrimSpace(r.Header.Get("X-API-Key")); k != "" {
		return k
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authz) > 7 && strings.EqualFold(authz[:7], "Bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	return ""
}

// requireCaller 优先校验 API Key（需配置 Auth.APIKey），否则回落到 Cookie 登录。
func (s *Server) requireCaller(w http.ResponseWriter, r *http.Request) (caller, bool) {
	if key := apiKeyFromRequest(r); key != "" {
		cfgKey := s.cfg.Auth.APIKey
		if cfgKey != "" && subtle.ConstantTimeCompare([]byte(key), []byte(cfgKey)) == 1 {
			return caller{OwnerID: voice.LocalOwner, APIKey: true}, true
		}
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "API Key 无效")
		return caller{}, false
	}
	u, ok := s.requireUser(w, r)
	if !ok {
		return caller{}, false
	}
	return caller{UserID: u.ID, OwnerID: u.ID}, true
}

func userToPB(u *auth.User) *pb.User {
	return &pb.User{
		Id:        u.ID,
		Email:     u.Email,
		Name:      u.Name,
		AvatarUrl: u.AvatarURL,
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeProto(w, http.StatusOK, &pb.HealthResponse{
		Ok:          true,
		EngineReady: s.engine != nil,
		Version:     Version,
	})
}
