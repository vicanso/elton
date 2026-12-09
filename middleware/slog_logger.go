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
	"log/slog"
	"net/http"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

// SlogLoggerConfig configures structured access logging via standard library log/slog.
type SlogLoggerConfig struct {
	Skipper elton.Skipper
	Logger  *slog.Logger
	Level   slog.Level
	// UseStatusLevel overrides Level based on HTTP status (>=500 Error, >=400 Warn, otherwise Level).
	UseStatusLevel bool
	Message        string
}

// NewDefaultSlogLogger returns a structured access logger writing to slog.Default() at Info level.
func NewDefaultSlogLogger() elton.Handler {
	return NewSlogLogger(SlogLoggerConfig{})
}

// NewSlogLogger creates a structured access logging middleware backed by log/slog.
func NewSlogLogger(config SlogLoggerConfig) elton.Handler {
	skipper := getSkipper(config.Skipper)
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	msg := config.Message
	if msg == "" {
		msg = "http request"
	}
	baseLevel := config.Level
	useStatusLevel := config.UseStatusLevel

	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		startedAt := time.Now()
		err := c.Next()

		statusCode := c.StatusCode
		if err != nil && statusCode == 0 {
			if he, ok := hes.As(err); ok {
				statusCode = he.StatusOrInternal()
			} else {
				statusCode = http.StatusInternalServerError
			}
		}
		if statusCode == 0 {
			statusCode = http.StatusOK
		}

		lvl := baseLevel
		if useStatusLevel {
			switch {
			case statusCode >= http.StatusInternalServerError:
				lvl = slog.LevelError
			case statusCode >= http.StatusBadRequest:
				lvl = slog.LevelWarn
			}
		}

		ctx := c.Context()
		if !logger.Enabled(ctx, lvl) {
			return err
		}

		respBytes := c.WrittenBytes()

		reqID := c.ID
		if reqID == "" {
			reqID = GetRequestID(c)
		}

		var attrs [8]slog.Attr
		n := 0
		attrs[n] = slog.String("method", c.Request.Method)
		n++
		attrs[n] = slog.String("path", c.Request.URL.Path)
		n++
		attrs[n] = slog.Int("status", statusCode)
		n++
		attrs[n] = slog.Duration("latency", time.Since(startedAt))
		n++
		attrs[n] = slog.Int64("bytes", respBytes)
		n++
		attrs[n] = slog.String("ip", c.RealIP())
		n++
		if reqID != "" {
			attrs[n] = slog.String("request_id", reqID)
			n++
		}
		if err != nil {
			attrs[n] = slog.String("error", err.Error())
			n++
		}
		logger.LogAttrs(ctx, lvl, msg, attrs[:n]...)
		return err
	}
}
