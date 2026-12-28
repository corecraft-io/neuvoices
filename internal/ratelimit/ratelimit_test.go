package ratelimit

import (
	"testing"
	"time"
)

func TestDisabledLimiter(t *testing.T) {
	l := New(Config{})
	if l.Enabled() {
		t.Fatal("zero config should be disabled")
	}
	rel, rej := l.AcquireTask("u1")
	if rej != nil || rel == nil {
		t.Fatalf("disabled limiter should allow: rej=%+v", rej)
	}
	rel()
}

func TestRateLimitBurstAndRefill(t *testing.T) {
	l := New(Config{RequestsPerMinute: 60, Burst: 2}) // 每秒补 1 个令牌
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }

	for i := 0; i < 2; i++ {
		rel, rej := l.AcquireTask("u1")
		if rej != nil {
			t.Fatalf("burst #%d rejected: %+v", i+1, rej)
		}
		rel()
	}
	if _, rej := l.AcquireTask("u1"); rej == nil || rej.Reason != ReasonRate {
		t.Fatalf("want rate rejection, got %+v", rej)
	} else if rej.RetryAfter <= 0 || rej.RetryAfter > time.Second {
		t.Fatalf("retry after=%v, want (0,1s]", rej.RetryAfter)
	}

	// 另一个 key 不受影响
	if rel, rej := l.AcquireTask("u2"); rej != nil {
		t.Fatalf("other key rejected: %+v", rej)
	} else {
		rel()
	}

	// 过 1 秒补 1 个令牌
	now = now.Add(time.Second)
	rel, rej := l.AcquireTask("u1")
	if rej != nil {
		t.Fatalf("after refill rejected: %+v", rej)
	}
	rel()

	// 再立即请求又被限流
	if _, rej := l.AcquireTask("u1"); rej == nil || rej.Reason != ReasonRate {
		t.Fatalf("want rate rejection after consuming refill, got %+v", rej)
	}
}

func TestBurstDefaultsToRequestsPerMinute(t *testing.T) {
	l := New(Config{RequestsPerMinute: 3})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		rel, rej := l.AcquireTask("u1")
		if rej != nil {
			t.Fatalf("request #%d rejected: %+v", i+1, rej)
		}
		rel()
	}
	if _, rej := l.AcquireTask("u1"); rej == nil || rej.Reason != ReasonRate {
		t.Fatalf("4th request should be rate limited, got %+v", rej)
	}
}

func TestConcurrentLimitAndIdempotentRelease(t *testing.T) {
	l := New(Config{RequestsPerMinute: 60, Burst: 10, MaxConcurrentPerUser: 2})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }

	rel1, rej := l.AcquireTask("u1")
	if rej != nil {
		t.Fatalf("acquire 1: %+v", rej)
	}
	rel2, rej := l.AcquireTask("u1")
	if rej != nil {
		t.Fatalf("acquire 2: %+v", rej)
	}
	if _, rej := l.AcquireTask("u1"); rej == nil || rej.Reason != ReasonConcurrent || rej.Limit != 2 {
		t.Fatalf("want concurrent rejection limit=2, got %+v", rej)
	}
	// 被并发拒绝的请求不应消耗令牌
	rel3, rej := l.AcquireTask("u2")
	if rej != nil {
		t.Fatalf("u2 acquire: %+v", rej)
	}
	rel3()

	// 重复 release 不应多释放：rel1 释放两次后仍只算释放一个槽位
	rel1()
	rel1()
	relA, rej := l.AcquireTask("u1") // inflight: rel2 + relA = 2
	if rej != nil {
		t.Fatalf("after one release should allow new task, got %+v", rej)
	}
	if _, rej := l.AcquireTask("u1"); rej == nil || rej.Reason != ReasonConcurrent {
		t.Fatalf("double release over-freed capacity, got %+v", rej)
	}
	rel2()
	rel2()
	relB, rej := l.AcquireTask("u1") // inflight: relA + relB = 2
	if rej != nil {
		t.Fatalf("after rel2 release should allow new task, got %+v", rej)
	}
	relA()
	relA()
	relB()
	relB()
	if rel5, rej := l.AcquireTask("u1"); rej != nil {
		t.Fatalf("after all releases should allow, got %+v", rej)
	} else {
		rel5()
	}
}

func TestConcurrentRejectionDoesNotConsumeRateToken(t *testing.T) {
	l := New(Config{RequestsPerMinute: 60, Burst: 2, MaxConcurrentPerUser: 1})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }

	rel1, rej := l.AcquireTask("u1")
	if rej != nil {
		t.Fatalf("first: %+v", rej)
	}
	if _, rej := l.AcquireTask("u1"); rej == nil || rej.Reason != ReasonConcurrent {
		t.Fatalf("want concurrent rejection, got %+v", rej)
	}
	rel1()
	// 令牌桶还剩 1 个（首次消耗 1 个，并发拒绝不应消耗），因此应允许再请求一次
	rel2, rej := l.AcquireTask("u1")
	if rej != nil {
		t.Fatalf("token should remain after rejected concurrent attempt: %+v", rej)
	}
	rel2()
}
