// MIT License

// Copyright (c) 2026 Tree Xie

// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:

// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.

// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package middleware

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/textproto"
	"strconv"
	"sync"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

const (
	// ErrRateLimiterCategory rate limiter error category
	ErrRateLimiterCategory = "elton-rate-limiter"

	defaultRateLimiterIdleTTL = 10 * time.Minute
	defaultRateLimiterMaxKeys = 65536
)

var (
	// ErrRateLimitExceeded returned when a client exceeds the configured request rate.
	ErrRateLimitExceeded = &hes.Error{
		StatusCode: http.StatusTooManyRequests,
		Message:    "too many requests",
		Category:   ErrRateLimiterCategory,
	}

	canonHeaderRateLimitLimit     = textproto.CanonicalMIMEHeaderKey("X-RateLimit-Limit")
	canonHeaderRateLimitRemaining = textproto.CanonicalMIMEHeaderKey("X-RateLimit-Remaining")
	canonHeaderRateLimitReset     = textproto.CanonicalMIMEHeaderKey("X-RateLimit-Reset")
	canonHeaderRetryAfter         = textproto.CanonicalMIMEHeaderKey("Retry-After")
)

type (
	// RateLimitResult describes the decision and remaining quota for a request.
	RateLimitResult struct {
		Allowed    bool
		Limit      int
		Remaining  int
		ResetAfter time.Duration
		RetryAfter time.Duration
	}

	// RateLimiterStore evaluates and tracks per-key rate limits.
	RateLimiterStore interface {
		Allow(ctx context.Context, key string) (RateLimitResult, error)
	}

	// MemoryRateLimiterConfig configures the built-in token-bucket MemoryRateLimiterStore.
	MemoryRateLimiterConfig struct {
		// Rate is the number of tokens refilled per second; must be > 0.
		Rate float64
		// Burst is the maximum bucket capacity; must be >= 1.
		Burst int
		// IdleTTL evicts buckets idle longer than this duration; defaults to 10m.
		IdleTTL time.Duration
		// MaxKeys limits tracked keys to bound memory; 0 uses 65536, < 0 disables capping.
		MaxKeys int
	}

	tokenBucket struct {
		tokens   float64
		lastSeen time.Time
	}

	// MemoryRateLimiterStore is a thread-safe in-memory token bucket store with bounded lazy eviction.
	MemoryRateLimiterStore struct {
		mu      sync.Mutex
		rate    float64
		burst   int
		idleTTL time.Duration
		maxKeys int
		ops     uint64
		buckets map[string]*tokenBucket
		nowFunc func() time.Time
	}

	// RateLimiterConfig configures the RateLimiter middleware.
	RateLimiterConfig struct {
		Skipper        elton.Skipper
		Store          RateLimiterStore
		KeyGenerator   func(*elton.Context) string
		DisableHeaders bool
		Error          error
	}
)

// NewMemoryRateLimiterStore creates a token-bucket rate limiter store.
func NewMemoryRateLimiterStore(config MemoryRateLimiterConfig) *MemoryRateLimiterStore {
	if config.Rate <= 0 {
		panic(errors.New("rate limiter rate must be greater than 0"))
	}
	if config.Burst <= 0 {
		panic(errors.New("rate limiter burst must be greater than 0"))
	}
	idleTTL := config.IdleTTL
	if idleTTL <= 0 {
		idleTTL = defaultRateLimiterIdleTTL
	}
	maxKeys := config.MaxKeys
	if maxKeys == 0 {
		maxKeys = defaultRateLimiterMaxKeys
	}
	return &MemoryRateLimiterStore{
		rate:    config.Rate,
		burst:   config.Burst,
		idleTTL: idleTTL,
		maxKeys: maxKeys,
		buckets: make(map[string]*tokenBucket, min(256, max(16, maxKeys))),
		nowFunc: time.Now,
	}
}

// Len returns the number of active tracked buckets.
func (s *MemoryRateLimiterStore) Len() int {
	s.mu.Lock()
	n := len(s.buckets)
	s.mu.Unlock()
	return n
}

func (s *MemoryRateLimiterStore) evictIdleLocked(now time.Time) {
	cutoff := now.Add(-s.idleTTL)
	for k, b := range s.buckets {
		if b.lastSeen.Before(cutoff) {
			delete(s.buckets, k)
		}
	}
}

func (s *MemoryRateLimiterStore) evictOldestLocked() {
	var oldestKey string
	var oldestTime time.Time
	first := true
	for k, b := range s.buckets {
		if first || b.lastSeen.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.lastSeen
			first = false
		}
	}
	if !first {
		delete(s.buckets, oldestKey)
	}
}

// Allow consumes one token for key if available.
func (s *MemoryRateLimiterStore) Allow(_ context.Context, key string) (RateLimitResult, error) {
	now := s.nowFunc()
	s.mu.Lock()
	defer s.mu.Unlock()

	s.ops++
	if s.ops&255 == 0 {
		s.evictIdleLocked(now)
	}

	b, exists := s.buckets[key]
	if !exists {
		if s.maxKeys > 0 && len(s.buckets) >= s.maxKeys {
			s.evictIdleLocked(now)
			if len(s.buckets) >= s.maxKeys {
				s.evictOldestLocked()
			}
		}
		b = &tokenBucket{
			tokens:   float64(s.burst),
			lastSeen: now,
		}
		s.buckets[key] = b
	} else {
		elapsed := now.Sub(b.lastSeen).Seconds()
		if elapsed > 0 {
			b.tokens = min(float64(s.burst), b.tokens+elapsed*s.rate)
		}
		b.lastSeen = now
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		remaining := int(b.tokens)
		resetSec := (float64(s.burst) - b.tokens) / s.rate
		return RateLimitResult{
			Allowed:    true,
			Limit:      s.burst,
			Remaining:  remaining,
			ResetAfter: time.Duration(resetSec * float64(time.Second)),
		}, nil
	}

	need := 1.0 - b.tokens
	retrySec := need / s.rate
	resetSec := (float64(s.burst) - b.tokens) / s.rate
	return RateLimitResult{
		Allowed:    false,
		Limit:      s.burst,
		Remaining:  0,
		ResetAfter: time.Duration(resetSec * float64(time.Second)),
		RetryAfter: time.Duration(retrySec * float64(time.Second)),
	}, nil
}

func ceilSecondsString(d time.Duration, minimum int) string {
	secs := int(math.Ceil(d.Seconds()))
	if secs < minimum {
		secs = minimum
	}
	return strconv.Itoa(secs)
}

// NewDefaultRateLimiter creates an in-memory per-ClientIP token-bucket rate limiter middleware.
func NewDefaultRateLimiter(rate float64, burst int) elton.Handler {
	store := NewMemoryRateLimiterStore(MemoryRateLimiterConfig{
		Rate:  rate,
		Burst: burst,
	})
	return NewRateLimiter(RateLimiterConfig{
		Store: store,
	})
}

// NewRateLimiter creates a rate limiter middleware backed by config.Store.
func NewRateLimiter(config RateLimiterConfig) elton.Handler {
	if config.Store == nil {
		panic(errors.New("require store for rate limiter"))
	}
	skipper := getSkipper(config.Skipper)
	keyGen := config.KeyGenerator
	if keyGen == nil {
		keyGen = func(c *elton.Context) string {
			return c.ClientIP()
		}
	}
	limitErr := config.Error
	if limitErr == nil {
		limitErr = ErrRateLimitExceeded
	}
	disableHeaders := config.DisableHeaders
	store := config.Store

	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		key := keyGen(c)
		res, err := store.Allow(c.Context(), key)
		if err != nil {
			return wrapAsHesError(err, ErrRateLimiterCategory)
		}
		if !disableHeaders {
			hdr := c.Header()
			hdr[canonHeaderRateLimitLimit] = []string{strconv.Itoa(res.Limit)}
			hdr[canonHeaderRateLimitRemaining] = []string{strconv.Itoa(max(0, res.Remaining))}
			hdr[canonHeaderRateLimitReset] = []string{ceilSecondsString(res.ResetAfter, 0)}
			if !res.Allowed {
				hdr[canonHeaderRetryAfter] = []string{ceilSecondsString(res.RetryAfter, 1)}
			}
		}
		if !res.Allowed {
			return limitErr
		}
		return c.Next()
	}
}
