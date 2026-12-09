// MIT License

// Copyright (c) 2026 Tree Xie

package middleware

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

func TestSlogLogger(t *testing.T) {
	assert := assert.New(t)

	t.Run("default slog logger", func(t *testing.T) {
		assert.NotNil(NewDefaultSlogLogger())
	})

	t.Run("structured fields and status level", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		fn := NewSlogLogger(SlogLoggerConfig{
			Logger:         logger,
			UseStatusLevel: true,
		})

		// 200 OK
		req := httptest.NewRequest(http.MethodGet, "/items/1", nil)
		c := elton.NewContext(httptest.NewRecorder(), req)
		c.ID = "req-123"
		c.Next = func() error {
			c.BodyBuffer = bytes.NewBufferString("hello")
			return nil
		}
		assert.Nil(fn(c))
		out := buf.String()
		assert.Contains(out, `"level":"INFO"`)
		assert.Contains(out, `"method":"GET"`)
		assert.Contains(out, `"path":"/items/1"`)
		assert.Contains(out, `"status":200`)
		assert.Contains(out, `"bytes":5`)
		assert.Contains(out, `"request_id":"req-123"`)

		// 400 Bad Request -> WARN
		buf.Reset()
		c = elton.NewContext(httptest.NewRecorder(), req)
		c.Next = func() error {
			return hes.New("bad input")
		}
		assert.NotNil(fn(c))
		assert.Contains(buf.String(), `"level":"WARN"`)
		assert.Contains(buf.String(), `"status":400`)

		// 500 Internal -> ERROR
		buf.Reset()
		c = elton.NewContext(httptest.NewRecorder(), req)
		c.Next = func() error {
			return errors.New("boom")
		}
		assert.NotNil(fn(c))
		assert.Contains(buf.String(), `"level":"ERROR"`)
		assert.Contains(buf.String(), `"status":500`)
		assert.Contains(buf.String(), `"error":"boom"`)
	})

	t.Run("skipper", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		fn := NewSlogLogger(SlogLoggerConfig{
			Logger:  logger,
			Skipper: func(_ *elton.Context) bool { return true },
		})
		c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		c.Next = func() error { return nil }
		assert.Nil(fn(c))
		assert.Empty(buf.String())
	})

	t.Run("tracks WrittenBytes across WrapHandler", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		e := elton.NewWithoutServer()
		e.Use(NewSlogLogger(SlogLoggerConfig{Logger: logger}))
		e.GET("/wrapped", elton.WrapHandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("stream-bytes"))
		}))
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/wrapped", nil))
		assert.Contains(buf.String(), `"bytes":12`)
	})
}
