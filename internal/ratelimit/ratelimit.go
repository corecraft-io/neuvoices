// Package ratelimit 提供按调用方维度的合成限流：
// 令牌桶限制每分钟请求数（支持突发），并可选限制同时进行/排队的合成任务数。
package ratelimit

import (
	"sync"
	"time"
)

const (
	ReasonRate       = "rate"       // 每分钟请求配额耗尽
	ReasonConcurrent = "concurrent" // 同时进行的任务数达到上限
)

// Config 是限流参数；RequestsPerMinute 与 MaxConcurrentPerUser 都为 0 时表示不限制。
type Config struct {
	RequestsPerMinute    int // 每个调用方平均每分钟最多合成请求数
	Burst                int // 令牌桶容量（瞬时突发上限）；<=0 时默认等于 RequestsPerMinute
	MaxConcurrentPerUser int // 每个调用方同时执行/排队的合成任务上限；0 表示不限制
}

// Rejection 描述一次被限流拒绝的原因。
type Rejection struct {
	Reason     string        // ReasonRate 或 ReasonConcurrent
	RetryAfter time.Duration // 仅 ReasonRate：建议等待多久再试
	Limit      int           // 仅 ReasonConcurrent：并发上限
}

type bucket struct {
	tokens float64
	last   time.Time
}

// Limiter 是并发安全的进程内限流器，按 key（用户/API Key）分别计数。
type Limiter struct {
	cfg      Config
	now      func() time.Time
	mu       sync.Mutex
	buckets  map[string]*bucket
	inflight map[string]int
}

// New 创建限流器；负值按 0 处理，Burst 为 0 且开启每分钟限流时默认等于 RequestsPerMinute。
func New(cfg Config) *Limiter {
	if cfg.RequestsPerMinute < 0 {
		cfg.RequestsPerMinute = 0
	}
	if cfg.Burst < 0 {
		cfg.Burst = 0
	}
	if cfg.MaxConcurrentPerUser < 0 {
		cfg.MaxConcurrentPerUser = 0
	}
	if cfg.RequestsPerMinute > 0 && cfg.Burst == 0 {
		cfg.Burst = cfg.RequestsPerMinute
	}
	return &Limiter{
		cfg:      cfg,
		now:      time.Now,
		buckets:  make(map[string]*bucket),
		inflight: make(map[string]int),
	}
}

// Enabled 返回是否配置了任意限制。
func (l *Limiter) Enabled() bool {
	return l != nil && (l.cfg.RequestsPerMinute > 0 || l.cfg.MaxConcurrentPerUser > 0)
}

// AcquireTask 尝试为 key 获取一次合成许可：同时检查并发上限与令牌桶配额。
// 成功时返回幂等的 release（任务结束/取消时必须调用）；失败时返回拒绝原因且不消耗配额。
func (l *Limiter) AcquireTask(key string) (release func(), rej *Rejection) {
	if !l.Enabled() {
		return func() {}, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.cfg.MaxConcurrentPerUser > 0 && l.inflight[key] >= l.cfg.MaxConcurrentPerUser {
		return nil, &Rejection{Reason: ReasonConcurrent, Limit: l.cfg.MaxConcurrentPerUser}
	}

	if l.cfg.RequestsPerMinute > 0 {
		now := l.now()
		capacity := float64(l.cfg.Burst)
		b := l.buckets[key]
		if b == nil {
			b = &bucket{tokens: capacity, last: now}
			l.buckets[key] = b
		} else if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
			b.tokens += elapsed * float64(l.cfg.RequestsPerMinute) / 60.0
			if b.tokens > capacity {
				b.tokens = capacity
			}
			b.last = now
		}
		if b.tokens < 1 {
			refillPerSec := float64(l.cfg.RequestsPerMinute) / 60.0
			wait := time.Duration((1 - b.tokens) / refillPerSec * float64(time.Second))
			if wait <= 0 {
				wait = time.Millisecond
			}
			return nil, &Rejection{Reason: ReasonRate, RetryAfter: wait}
		}
		b.tokens--
	}

	l.inflight[key]++
	var once sync.Once
	release = func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.inflight[key] > 0 {
				l.inflight[key]--
				if l.inflight[key] == 0 {
					delete(l.inflight, key)
				}
			}
		})
	}
	return release, nil
}
