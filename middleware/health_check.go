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
	"net/http"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

const (
	defaultLivenessPath  = "/healthz"
	defaultReadinessPath = "/readyz"
	defaultHealthTimeout = 2 * time.Second
)

type (
	// HealthChecker probes a dependency for readiness. Returning nil indicates healthy.
	HealthChecker func(ctx context.Context) error

	// HealthCheckConfig configures liveness and readiness probe endpoints.
	// Use "-" for LivenessPath or ReadinessPath to disable that probe.
	HealthCheckConfig struct {
		Skipper       elton.Skipper
		LivenessPath  string
		ReadinessPath string
		Checkers      map[string]HealthChecker
		Timeout       time.Duration
	}
)

func newLivenessHandler() elton.Handler {
	return func(c *elton.Context) error {
		c.StatusCode = http.StatusOK
		c.SetHeader(elton.HeaderContentType, elton.MIMEApplicationJSON)
		c.AcquireBodyBuffer().WriteString(`{"status":"ok"}`)
		return nil
	}
}

func writeHealthJSON(c *elton.Context, statusCode int, v any) error {
	buf := c.AcquireBodyBuffer()
	if err := encodeJSON(buf, v); err != nil {
		c.BodyBuffer = nil
		return hes.Wrap(err, hes.WithCategory(elton.ErrCategory))
	}
	c.StatusCode = statusCode
	c.SetHeader(elton.HeaderContentType, elton.MIMEApplicationJSON)
	return nil
}

func newReadinessHandler(checkers map[string]HealthChecker, timeout time.Duration) elton.Handler {
	if timeout <= 0 {
		timeout = defaultHealthTimeout
	}
	return func(c *elton.Context) error {
		if e := c.Elton(); e != nil && !e.Running() {
			return writeHealthJSON(c, http.StatusServiceUnavailable, map[string]any{
				"status": "unavailable",
				"reason": "server is not running",
			})
		}
		if len(checkers) == 0 {
			c.StatusCode = http.StatusOK
			c.SetHeader(elton.HeaderContentType, elton.MIMEApplicationJSON)
			c.AcquireBodyBuffer().WriteString(`{"status":"ok"}`)
			return nil
		}

		ctx, cancel := context.WithTimeout(c.Context(), timeout)
		defer cancel()

		results := make(map[string]string, len(checkers))
		healthy := true
		for name, fn := range checkers {
			if fn == nil {
				continue
			}
			if err := fn(ctx); err != nil {
				healthy = false
				results[name] = err.Error()
			} else {
				results[name] = "ok"
			}
		}

		if !healthy {
			return writeHealthJSON(c, http.StatusServiceUnavailable, map[string]any{
				"status": "unavailable",
				"checks": results,
			})
		}
		return writeHealthJSON(c, http.StatusOK, map[string]any{
			"status": "ok",
			"checks": results,
		})
	}
}

// NewHealthCheck returns a middleware serving liveness (/healthz) and readiness (/readyz) probes.
func NewHealthCheck(config HealthCheckConfig) elton.Handler {
	skipper := getSkipper(config.Skipper)
	livePath := config.LivenessPath
	if livePath == "" {
		livePath = defaultLivenessPath
	}
	readyPath := config.ReadinessPath
	if readyPath == "" {
		readyPath = defaultReadinessPath
	}
	liveHandler := newLivenessHandler()
	readyHandler := newReadinessHandler(config.Checkers, config.Timeout)

	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		method := c.Request.Method
		if method != http.MethodGet && method != http.MethodHead {
			return c.Next()
		}
		p := c.Request.URL.Path
		if livePath != "-" && p == livePath {
			return liveHandler(c)
		}
		if readyPath != "-" && p == readyPath {
			return readyHandler(c)
		}
		return c.Next()
	}
}
