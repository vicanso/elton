// MIT License

// Copyright (c) 2026 Tree Xie

package middleware

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
)

func TestHealthCheck(t *testing.T) {
	assert := assert.New(t)

	t.Run("liveness and readiness default paths", func(t *testing.T) {
		e := elton.NewWithoutServer()
		e.Use(NewHealthCheck(HealthCheckConfig{
			Checkers: map[string]HealthChecker{
				"db": func(_ context.Context) error { return nil },
			},
			Timeout: time.Second,
		}))
		e.GET("/api", func(c *elton.Context) error {
			c.BodyBuffer = bytes.NewBufferString("api")
			return nil
		})

		// /healthz
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)
		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal(`{"status":"ok"}`, resp.Body.String())

		// /readyz
		req = httptest.NewRequest(http.MethodGet, "/readyz", nil)
		resp = httptest.NewRecorder()
		e.ServeHTTP(resp, req)
		assert.Equal(http.StatusOK, resp.Code)
		assert.Contains(resp.Body.String(), `"status":"ok"`)
		assert.Contains(resp.Body.String(), `"db":"ok"`)

		// Normal route still works
		req = httptest.NewRequest(http.MethodGet, "/api", nil)
		resp = httptest.NewRecorder()
		e.ServeHTTP(resp, req)
		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal("api", resp.Body.String())

		// POST /healthz passes through to normal routing (404)
		req = httptest.NewRequest(http.MethodPost, "/healthz", nil)
		resp = httptest.NewRecorder()
		e.ServeHTTP(resp, req)
		assert.Equal(http.StatusNotFound, resp.Code)
	})

	t.Run("unhealthy dependency returns 503", func(t *testing.T) {
		e := elton.NewWithoutServer()
		e.Use(NewHealthCheck(HealthCheckConfig{
			Checkers: map[string]HealthChecker{
				"db":    func(_ context.Context) error { return nil },
				"redis": func(_ context.Context) error { return errors.New("connection refused") },
			},
		}))
		req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)
		assert.Equal(http.StatusServiceUnavailable, resp.Code)
		assert.Contains(resp.Body.String(), `"status":"unavailable"`)
		assert.Contains(resp.Body.String(), `"redis":"connection refused"`)
	})

	t.Run("closing elton returns 503 on readiness handler", func(t *testing.T) {
		e := elton.New()
		inHandler := make(chan struct{})
		proceed := make(chan struct{})
		readyHandler := newReadinessHandler(nil, 0)

		e.GET("/readyz", func(c *elton.Context) error {
			close(inHandler)
			<-proceed
			return readyHandler(c)
		})

		doneServe := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
			doneServe <- rec
		}()

		<-inHandler
		doneClose := make(chan error, 1)
		go func() {
			doneClose <- e.GracefulClose(context.Background(), 20*time.Millisecond)
		}()
		for e.Running() {
			time.Sleep(time.Millisecond)
		}
		close(proceed)

		resp := <-doneServe
		assert.Equal(http.StatusServiceUnavailable, resp.Code)
		assert.Contains(resp.Body.String(), `"reason":"server is not running"`)
		assert.Nil(<-doneClose)
	})

	t.Run("skipper and disabled path", func(t *testing.T) {
		fn := NewHealthCheck(HealthCheckConfig{
			LivenessPath:  "-",
			ReadinessPath: "/ready",
			Skipper:       func(c *elton.Context) bool { return c.GetRequestHeader("X-Skip") == "1" },
		})
		c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ready", nil))
		c.SetRequestHeader("X-Skip", "1")
		called := false
		c.Next = func() error {
			called = true
			return nil
		}
		assert.Nil(fn(c))
		assert.True(called)
	})
}
