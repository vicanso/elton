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
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
)

func TestFullStackE2E(t *testing.T) {
	assert := assert.New(t)

	var logBuf bytes.Buffer
	var logMu sync.Mutex
	syncHandler := slog.NewJSONHandler(&lockedWriter{mu: &logMu, w: &logBuf}, &slog.HandlerOptions{Level: slog.LevelInfo})
	slogger := slog.New(syncHandler)

	store := NewLRUStoreWithConfig(LRUStoreConfig{
		MaxEntries: 128,
		MaxBytes:   1 << 20,
		UsePeek:    true,
	})
	rlStore := NewMemoryRateLimiterStore(MemoryRateLimiterConfig{
		Rate:  1,
		Burst: 2,
	})

	e := elton.NewWithoutServer()
	// Outer structured logging + security headers + compress (unwinds after Responder/ETag/Fresh)
	e.Use(NewSlogLogger(SlogLoggerConfig{
		Logger:         slogger,
		UseStatusLevel: true,
	}))
	e.Use(NewDefaultSecurityHeaders())
	e.Use(NewCompress(NewCompressConfig(
		NewBrCompressor(),
		NewGzipCompressor(),
	)))
	e.Use(Recommended()...)
	e.Use(NewRateLimiter(RateLimiterConfig{
		Store: rlStore,
		KeyGenerator: func(c *elton.Context) string {
			return c.Request.RemoteAddr
		},
	}))
	e.Use(NewDefaultCORS())
	e.Use(NewHealthCheck(HealthCheckConfig{
		Checkers: map[string]HealthChecker{
			"cache": func(_ context.Context) error { return nil },
		},
	}))

	// Route group with Group.Use middleware
	api := elton.NewGroup("/api")
	api.Use(func(c *elton.Context) error {
		c.SetHeader("X-API-Group", "v2")
		return c.Next()
	})
	api.POST("/items", func(c *elton.Context) error {
		var in struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(c.RequestBody, &in); err != nil {
			return err
		}
		c.StatusCode = http.StatusCreated
		c.Body = map[string]any{"created": in.Name}
		return nil
	})

	// Cache middleware inside a subgroup so SSE & rate-limiter endpoints stay uncached as configured
	cachedGroup := api.NewGroup("/cached")
	cachedGroup.Use(NewDefaultCache(store))

	var sfPublicCalls atomic.Int32
	cachedGroup.GET("/public", func(c *elton.Context) error {
		sfPublicCalls.Add(1)
		time.Sleep(15 * time.Millisecond)
		c.CacheMaxAge(time.Minute)
		c.Body = map[string]any{
			"msg": strings.Repeat("elton-e2e-cache-payload-", 40),
		}
		return nil
	})

	var sfPrivateCalls atomic.Int32
	cachedGroup.GET("/private", func(c *elton.Context) error {
		n := sfPrivateCalls.Add(1)
		time.Sleep(10 * time.Millisecond)
		c.SetHeader(elton.HeaderCacheControl, "private, max-age=60")
		c.SetHeader(elton.HeaderSetCookie, fmt.Sprintf("sid=%d", n))
		c.Body = fmt.Sprintf("secret-%s", c.GetRequestHeader("X-User"))
		return nil
	})
	e.AddGroup(api)

	bigPayload := strings.Repeat("compressible-e2e-json-item-", 60)
	e.GET("/big", func(c *elton.Context) error {
		c.Body = map[string]string{"data": bigPayload}
		return nil
	})

	e.GET("/events", func(c *elton.Context) error {
		sse, err := c.SSE()
		if err != nil {
			return err
		}
		if err := sse.Send(elton.SSEEvent{ID: "1", Event: "ping", Data: "pong"}); err != nil {
			return err
		}
		return sse.SendJSON("done", map[string]bool{"ok": true})
	})

	t.Run("CORS OPTIONS preflight on POST-only route omits Allow", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodOptions, "/api/items", nil)
		req.RemoteAddr = "10.1.0.1:1000"
		req.Header.Set("Origin", "https://example.com")
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)

		assert.Equal(http.StatusNoContent, resp.Code)
		assert.Empty(resp.Header().Get("Allow"))
		assert.Equal("*", resp.Header().Get("Access-Control-Allow-Origin"))
		assert.Equal("nosniff", resp.Header().Get("X-Content-Type-Options"))
		assert.NotEmpty(resp.Header().Get(HeaderXRequestID))
	})

	t.Run("404 and 405 traverse global middleware", func(t *testing.T) {
		req404 := httptest.NewRequest(http.MethodGet, "/no-such-route", nil)
		req404.RemoteAddr = "10.1.0.2:1000"
		resp404 := httptest.NewRecorder()
		e.ServeHTTP(resp404, req404)
		assert.Equal(http.StatusNotFound, resp404.Code)
		assert.Equal("nosniff", resp404.Header().Get("X-Content-Type-Options"))
		assert.NotEmpty(resp404.Header().Get(HeaderXRequestID))

		req405 := httptest.NewRequest(http.MethodDelete, "/api/items", nil)
		req405.RemoteAddr = "10.1.0.3:1000"
		resp405 := httptest.NewRecorder()
		e.ServeHTTP(resp405, req405)
		assert.Equal(http.StatusMethodNotAllowed, resp405.Code)
		assert.Contains(resp405.Header().Get("Allow"), http.MethodPost)
		assert.Equal("nosniff", resp405.Header().Get("X-Content-Type-Options"))
		assert.NotEmpty(resp405.Header().Get(HeaderXRequestID))
	})

	t.Run("Compressed JSON with ETag and 304 Fresh", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/big", nil)
		req.RemoteAddr = "10.1.0.4:1000"
		req.Header.Set(elton.HeaderAcceptEncoding, "gzip")
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)

		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal(elton.Gzip, resp.Header().Get(elton.HeaderContentEncoding))
		etag := resp.Header().Get(elton.HeaderETag)
		assert.True(strings.HasPrefix(etag, `W/"`))

		gr, err := gzip.NewReader(resp.Body)
		assert.Nil(err)
		raw, err := io.ReadAll(gr)
		assert.Nil(err)
		_ = gr.Close()
		assert.Contains(string(raw), bigPayload)

		// Follow-up request with weak ETag receives 304 Not Modified
		req304 := httptest.NewRequest(http.MethodGet, "/big", nil)
		req304.RemoteAddr = "10.1.0.5:1000"
		req304.Header.Set(elton.HeaderIfNoneMatch, etag)
		resp304 := httptest.NewRecorder()
		e.ServeHTTP(resp304, req304)
		assert.Equal(http.StatusNotModified, resp304.Code)
		assert.Empty(resp304.Body.Len())
	})

	t.Run("Group route BodyParser POST", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/items", strings.NewReader(`{"name":"widget"}`))
		req.RemoteAddr = "10.1.0.6:1000"
		req.Header.Set(elton.HeaderContentType, elton.MIMEApplicationJSON)
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)

		assert.Equal(http.StatusCreated, resp.Code)
		assert.Equal("v2", resp.Header().Get("X-API-Group"))
		assert.JSONEq(`{"created":"widget"}`, resp.Body.String())
	})

	t.Run("Cache Singleflight 32-goroutine hit sharing and private isolation", func(t *testing.T) {
		const n = 32
		var wg sync.WaitGroup
		wg.Add(n)
		for i := 0; i < n; i++ {
			go func(idx int) {
				defer wg.Done()
				req := httptest.NewRequest(http.MethodGet, "/api/cached/public", nil)
				req.RemoteAddr = fmt.Sprintf("10.2.0.%d:1000", idx+1)
				resp := httptest.NewRecorder()
				e.ServeHTTP(resp, req)
				assert.Equal(http.StatusOK, resp.Code)
				assert.Contains(resp.Body.String(), "elton-e2e-cache-payload-")
			}(i)
		}
		wg.Wait()
		assert.Equal(int32(1), sfPublicCalls.Load())

		// Private + Set-Cookie must NEVER share across callers
		wg.Add(n)
		privBodies := make([]string, n)
		for i := 0; i < n; i++ {
			go func(idx int) {
				defer wg.Done()
				req := httptest.NewRequest(http.MethodGet, "/api/cached/private", nil)
				req.RemoteAddr = fmt.Sprintf("10.3.0.%d:1000", idx+1)
				req.Header.Set("X-User", fmt.Sprintf("u%d", idx))
				resp := httptest.NewRecorder()
				e.ServeHTTP(resp, req)
				assert.Equal(http.StatusOK, resp.Code)
				privBodies[idx] = resp.Body.String()
			}(i)
		}
		wg.Wait()
		assert.Equal(int32(n), sfPrivateCalls.Load())
		for i := 0; i < n; i++ {
			assert.Equal(fmt.Sprintf("secret-u%d", i), privBodies[i])
		}
	})

	t.Run("RateLimiter returns 429 with Retry-After after burst", func(t *testing.T) {
		for i := 0; i < 2; i++ {
			req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			req.RemoteAddr = "10.9.9.9:1000"
			resp := httptest.NewRecorder()
			e.ServeHTTP(resp, req)
			assert.Equal(http.StatusOK, resp.Code)
		}
		req3 := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		req3.RemoteAddr = "10.9.9.9:1000"
		resp3 := httptest.NewRecorder()
		e.ServeHTTP(resp3, req3)
		assert.Equal(http.StatusTooManyRequests, resp3.Code)
		assert.NotEmpty(resp3.Header().Get("Retry-After"))
	})

	t.Run("HealthCheck liveness and readiness", func(t *testing.T) {
		for _, p := range []string{"/healthz", "/readyz"} {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			req.RemoteAddr = "10.8.8.8:1000"
			resp := httptest.NewRecorder()
			e.ServeHTTP(resp, req)
			assert.Equal(http.StatusOK, resp.Code, p)
			assert.Contains(resp.Body.String(), `"status":"ok"`, p)
		}
	})

	t.Run("SSE stream through global middleware", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/events", nil)
		req.RemoteAddr = "10.7.7.7:1000"
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)
		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal(elton.MIMETextEventStream, resp.Header().Get(elton.HeaderContentType))
		assert.Equal("nosniff", resp.Header().Get("X-Content-Type-Options"))
		assert.Contains(resp.Body.String(), "event: ping\n")
		assert.Contains(resp.Body.String(), "data: {\"ok\":true}\n")
	})

	// SlogLogger recorded structured JSON logs including 404/405/429/200/304
	logMu.Lock()
	logs := logBuf.String()
	logMu.Unlock()
	assert.Contains(logs, `"status":404`)
	assert.Contains(logs, `"status":405`)
	assert.Contains(logs, `"status":429`)
	assert.Contains(logs, `"status":304`)
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestStreamJSONCompressedE2E(t *testing.T) {
	assert := assert.New(t)
	e := elton.NewWithoutServer()
	e.Use(NewRecover())
	e.Use(NewDefaultError())
	e.Use(NewCompress(NewCompressConfig(NewGzipCompressor())))
	e.Use(NewResponder(ResponderConfig{
		Stream: true,
	}))

	var sawNilBodyBuf bool
	e.Use(func(c *elton.Context) error {
		err := c.Next()
		// Middleware unwinding between Responder(Stream: true) and Compress sees c.BodyBuffer == nil
		sawNilBodyBuf = c.BodyBuffer == nil
		return err
	})

	largeMsg := strings.Repeat("jsonv2-streaming-chunk-", 80)
	e.POST("/stream", func(c *elton.Context) error {
		c.StatusCode = http.StatusCreated
		c.Body = map[string]any{
			"ok":      true,
			"message": largeMsg,
		}
		return nil
	})

	req := httptest.NewRequest(http.MethodPost, "/stream", nil)
	req.Header.Set(elton.HeaderAcceptEncoding, "gzip")
	resp := httptest.NewRecorder()
	e.ServeHTTP(resp, req)

	assert.True(sawNilBodyBuf)
	assert.Equal(http.StatusCreated, resp.Code)
	assert.Equal(elton.Gzip, resp.Header().Get(elton.HeaderContentEncoding))
	assert.Equal(elton.MIMEApplicationJSON, resp.Header().Get(elton.HeaderContentType))

	gr, err := gzip.NewReader(resp.Body)
	assert.Nil(err)
	raw, err := io.ReadAll(gr)
	assert.Nil(err)
	_ = gr.Close()

	var out map[string]any
	assert.Nil(json.Unmarshal(raw, &out))
	assert.Equal(true, out["ok"])
	assert.Equal(largeMsg, out["message"])
}
