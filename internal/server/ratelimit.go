package server

import (
	"crypto/subtle"
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/corecraft-io/neuvoices/internal/ratelimit"
	"github.com/corecraft-io/neuvoices/internal/voice"
)

// callerKey 生成限流 key：Cookie 登录用户按用户 ID，API Key 共用 local。
func callerKey(c caller) string {
	if c.APIKey {
		return "api:" + voice.LocalOwner
	}
	if c.UserID != "" {
		return "user:" + c.UserID
	}
	return "owner:" + c.OwnerID
}

type rateRejection struct {
	code       string
	message    string
	retryAfter int
}

// acquireSynthesis 为一次合成请求申请限流许可（同时覆盖每分钟配额与并发上限）。
func (s *Server) acquireSynthesis(c caller) (func(), *rateRejection) {
	release, rej := s.limiter.AcquireTask(callerKey(c))
	if rej == nil {
		return release, nil
	}
	if rej.Reason == ratelimit.ReasonConcurrent {
		return nil, &rateRejection{
			code:    "TOO_MANY_CONCURRENT",
			message: fmt.Sprintf("当前账号同时进行的合成任务已达上限（%d），请稍后再试", rej.Limit),
		}
	}
	secs := int(math.Ceil(rej.RetryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return nil, &rateRejection{
		code:       "RATE_LIMITED",
		message:    fmt.Sprintf("请求过于频繁，请 %d 秒后重试", secs),
		retryAfter: secs,
	}
}

// requestCaller 解析请求身份但不写响应；无效/缺失凭据交给内层处理器返回 401。
func (s *Server) requestCaller(r *http.Request) (caller, bool) {
	if key := apiKeyFromRequest(r); key != "" {
		cfgKey := s.cfg.Auth.APIKey
		if cfgKey != "" && subtle.ConstantTimeCompare([]byte(key), []byte(cfgKey)) == 1 {
			return caller{OwnerID: voice.LocalOwner, APIKey: true}, true
		}
		return caller{}, false
	}
	uid, ok := s.tokens.UserIDFromRequest(r)
	if !ok {
		return caller{}, false
	}
	return caller{UserID: uid, OwnerID: uid}, true
}

// rateLimitMiddleware 是合成类 REST 路由的限流中间件；认证与业务校验仍由内层处理器完成。
func (s *Server) rateLimitMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.limiter.Enabled() {
			next(w, r)
			return
		}
		c, ok := s.requestCaller(r)
		if !ok {
			next(w, r)
			return
		}
		release, rej := s.acquireSynthesis(c)
		if rej != nil {
			if rej.retryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(rej.retryAfter))
			}
			writeError(w, http.StatusTooManyRequests, rej.code, rej.message)
			return
		}
		defer release()
		next(w, r)
	}
}
