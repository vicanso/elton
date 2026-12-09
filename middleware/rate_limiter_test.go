// MIT License

// Copyright (c) 2026 Tree Xie

package middleware

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
)

type errRateLimitStore struct {
	err error
}

func (s errRateLimitStore) Allow(_ context.Context, _ string) (RateLimitResult, error) {
	return RateLimitResult{}, s.err
}

func TestMemoryRateLimiterStore(t *testing.T) {
	assert := assert.New(t)

	assert.Panics(func() {
		NewMemoryRateLimiterStore(MemoryRateLimiterConfig{Rate: 0, Burst: 1})
	})
	assert.Panics(func() {
		NewMemoryRateLimiterStore(MemoryRateLimiterConfig{Rate: 1, Burst: 0})
	})

	now := time.Unix(1700000000, 0)
	store := NewMemoryRateLimiterStore(MemoryRateLimiterConfig{
		Rate:    2,
		Burst:   3,
		IdleTTL: 5 * time.Second,
		MaxKeys: 2,
	})
	store.nowFunc = func() time.Time { return now }

	// Consume full burst of 3.
	for i := 2; i >= 0; i-- {
		res, err := store.Allow(context.Background(), "ip1")
		assert.Nil(err)
		assert.True(res.Allowed)
		assert.Equal(3, res.Limit)
		assert.Equal(i, res.Remaining)
	}

	// 4th request denied with RetryAfter.
	res, err := store.Allow(context.Background(), "ip1")
	assert.Nil(err)
	assert.False(res.Allowed)
	assert.Equal(0, res.Remaining)
	assert.True(res.RetryAfter > 0)

	// Advance 1 second -> refills 2 tokens.
	now = now.Add(time.Second)
	res, err = store.Allow(context.Background(), "ip1")
	assert.Nil(err)
	assert.True(res.Allowed)
	assert.Equal(1, res.Remaining)

	// MaxKeys cap: adding ip2 and ip3 evicts oldest (ip1).
	now = now.Add(time.Second)
	_, err = store.Allow(context.Background(), "ip2")
	assert.Nil(err)
	now = now.Add(time.Second)
	_, err = store.Allow(context.Background(), "ip3")
	assert.Nil(err)
	assert.Equal(2, store.Len())

	// IdleTTL periodic cleanup after 256 ops.
	now = now.Add(10 * time.Second)
	for i := 0; i < 260; i++ {
		_, err = store.Allow(context.Background(), "fresh")
		assert.Nil(err)
	}
	assert.Equal(1, store.Len())
}

func TestRateLimiterMiddleware(t *testing.T) {
	assert := assert.New(t)

	assert.Panics(func() {
		NewRateLimiter(RateLimiterConfig{})
	})

	t.Run("default rate limiter allow and deny", func(t *testing.T) {
		e := elton.NewWithoutServer()
		e.Use(NewDefaultError())
		e.Use(NewDefaultRateLimiter(1, 2))
		e.GET("/ping", func(c *elton.Context) error {
			c.BodyBuffer = bytes.NewBufferString("pong")
			return nil
		})

		for i := 0; i < 2; i++ {
			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			req.RemoteAddr = "10.0.0.1:1234"
			resp := httptest.NewRecorder()
			e.ServeHTTP(resp, req)
			assert.Equal(http.StatusOK, resp.Code)
			assert.Equal("2", resp.Header().Get("X-RateLimit-Limit"))
		}

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.RemoteAddr = "10.0.0.1:1234"
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)
		assert.Equal(http.StatusTooManyRequests, resp.Code)
		assert.Equal("0", resp.Header().Get("X-RateLimit-Remaining"))
		assert.Equal("1", resp.Header().Get("Retry-After"))
	})

	t.Run("custom key, skipper, disable headers, store error", func(t *testing.T) {
		store := NewMemoryRateLimiterStore(MemoryRateLimiterConfig{Rate: 10, Burst: 1})
		customErr := errors.New("custom rate err")
		fn := NewRateLimiter(RateLimiterConfig{
			Store:          store,
			KeyGenerator:   func(c *elton.Context) string { return c.GetRequestHeader("X-API-Key") },
			DisableHeaders: true,
			Error:          customErr,
			Skipper: func(c *elton.Context) bool {
				return c.GetRequestHeader("X-Skip") == "1"
			},
		})

		// Skipped
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Skip", "1")
		c := elton.NewContext(httptest.NewRecorder(), req)
		c.Next = func() error { return nil }
		assert.Nil(fn(c))

		// Key k1 allowed, headers disabled
		req = httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-API-Key", "k1")
		c = elton.NewContext(httptest.NewRecorder(), req)
		c.Next = func() error { return nil }
		assert.Nil(fn(c))
		assert.Empty(c.GetHeader("X-RateLimit-Limit"))

		// Key k1 second call exceeds limit
		c = elton.NewContext(httptest.NewRecorder(), req)
		c.Next = func() error { return nil }
		assert.Equal(customErr, fn(c))

		// Store error wrapped as hes.Error
		errFn := NewRateLimiter(RateLimiterConfig{
			Store: errRateLimitStore{err: errors.New("redis down")},
		})
		c = elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		err := errFn(c)
		assert.NotNil(err)
		assert.Contains(err.Error(), "redis down")
	})

	t.Run("concurrent race check", func(t *testing.T) {
		fn := NewDefaultRateLimiter(1000, 50)
		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 50; i++ {
					req := httptest.NewRequest(http.MethodGet, "/", nil)
					req.RemoteAddr = "1.2.3.4:5678"
					c := elton.NewContext(httptest.NewRecorder(), req)
					c.Next = func() error { return nil }
					_ = fn(c)
				}
			}()
		}
		wg.Wait()
	})
}
