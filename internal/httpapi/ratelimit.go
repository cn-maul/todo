package httpapi

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/cn-maul/todo/internal/config"
)

// chatRateLimiter is a token bucket sized from TODO_RATE_LIMIT_CHAT. A single
// authenticated user shares one bucket, which caps both accidental loops and
// a stolen token burning paid LLM quota.
type chatRateLimiter struct {
	mu            sync.Mutex
	capacity      float64
	tokens        float64
	ratePerSecond float64
	last          time.Time
}

func newChatRateLimiter(rl config.RateLimit) *chatRateLimiter {
	if !rl.Enabled() {
		return nil
	}
	return &chatRateLimiter{
		capacity:      float64(rl.Count),
		tokens:        float64(rl.Count),
		ratePerSecond: float64(rl.Count) / rl.Per.Seconds(),
		last:          time.Now(),
	}
}

// allow consumes one token. When the bucket is empty it returns how long the
// caller should wait before retrying.
func (l *chatRateLimiter) allow(now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens = math.Min(l.capacity, l.tokens+elapsed*l.ratePerSecond)
		l.last = now
	}
	if l.tokens >= 1 {
		l.tokens--
		return true, 0
	}
	wait := time.Duration((1 - l.tokens) / l.ratePerSecond * float64(time.Second))
	if wait < time.Second {
		wait = time.Second
	}
	return false, wait
}

// chatRateLimited wraps a handler with the chat budget. When no limit is
// configured it is a no-op. 429 responses carry Retry-After as required by the
// API contract.
func (s *Server) chatRateLimited(next http.HandlerFunc) http.HandlerFunc {
	if s.chatLimiter == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ok, retry := s.chatLimiter.allow(time.Now())
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
			writeError(w, http.StatusTooManyRequests, "rate_limited", "请求过于频繁，请稍后重试")
			return
		}
		next(w, r)
	}
}
