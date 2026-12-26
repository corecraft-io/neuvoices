package server

import (
	"encoding/json"
	"net/http"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/zeromicro/go-zero/core/logx"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
	"github.com/corecraft-io/neuvoices/internal/auth"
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
