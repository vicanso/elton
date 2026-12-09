// MIT License

// Copyright (c) 2026 Tree Xie

package elton

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

type nonFlusherWriter struct {
	hdr  http.Header
	code int
	buf  []byte
}

func (w *nonFlusherWriter) Header() http.Header {
	if w.hdr == nil {
		w.hdr = make(http.Header)
	}
	return w.hdr
}

func (w *nonFlusherWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	return len(p), nil
}

func (w *nonFlusherWriter) WriteHeader(code int) {
	w.code = code
}

type failingWriter struct {
	nonFlusherWriter
	failAfterHeaders bool
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.failAfterHeaders {
		return 0, errors.New("write closed")
	}
	return w.nonFlusherWriter.Write(p)
}

type failingFlushWriter struct {
	nonFlusherWriter
	failFlush error
}

func (w *failingFlushWriter) FlushError() error {
	return w.failFlush
}

func TestSSEWriter(t *testing.T) {
	assert := assert.New(t)

	t.Run("nil response error", func(t *testing.T) {
		c := NewContext(nil, httptest.NewRequest(http.MethodGet, "/events", nil))
		_, err := c.SSE()
		assert.NotNil(err)
	})

	t.Run("full stream via elton", func(t *testing.T) {
		e := NewWithoutServer()
		var written int64
		e.GET("/events", func(c *Context) error {
			sse, err := c.SSE()
			assert.Nil(err)
			assert.True(c.Committed)

			assert.Nil(sse.Comment("keepalive\nline2"))
			assert.Nil(sse.SendData("hello"))
			assert.Nil(sse.Send(SSEEvent{
				ID:    "1\r\n",
				Event: "update\n",
				Retry: 3000,
				Data:  "line1\r\nline2",
			}))
			assert.Nil(sse.SendJSON("payload", map[string]any{"ok": true}))
			assert.NotNil(sse.SendJSON("bad", func() {}))
			assert.Nil(sse.Flush())
			written = c.WrittenBytes()
			return nil
		})

		req := httptest.NewRequest(http.MethodGet, "/events", nil)
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)

		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal(MIMETextEventStream, resp.Header().Get(HeaderContentType))
		assert.Equal("no-cache", resp.Header().Get(HeaderCacheControl))
		assert.True(resp.Flushed)

		expected := "" +
			": keepalive\n" +
			": line2\n\n" +
			"data: hello\n\n" +
			"id: 1\n" +
			"event: update\n" +
			"retry: 3000\n" +
			"data: line1\n" +
			"data: line2\n\n" +
			"event: payload\n" +
			"data: {\"ok\":true}\n\n"
		assert.Equal(expected, resp.Body.String())
		assert.Equal(int64(len(expected)), written)
	})

	t.Run("non-flusher and write errors", func(t *testing.T) {
		w := &nonFlusherWriter{}
		c := NewContext(w, httptest.NewRequest(http.MethodGet, "/events", nil))
		sse, err := c.SSE()
		assert.Nil(err)
		assert.Nil(sse.SendData("ok"))
		assert.Equal("data: ok\n\n", string(w.buf))

		fw := &failingWriter{failAfterHeaders: true}
		c2 := NewContext(fw, httptest.NewRequest(http.MethodGet, "/events", nil))
		sse2, err := c2.SSE()
		assert.Nil(err)
		assert.NotNil(sse2.SendData("x"))
		assert.NotNil(sse2.Comment("c"))

		// Nil ResponseController & FlushError paths
		directSSE := &SSEWriter{w: &nonFlusherWriter{}}
		assert.Nil(directSSE.Flush())

		ffw := &failingFlushWriter{failFlush: errors.New("flush boom")}
		c3 := NewContext(ffw, httptest.NewRequest(http.MethodGet, "/events", nil))
		_, err = c3.SSE()
		assert.EqualError(err, "flush boom")

		directFailSSE := &SSEWriter{w: ffw, rc: http.NewResponseController(ffw)}
		assert.EqualError(directFailSSE.Flush(), "flush boom")
	})
}
