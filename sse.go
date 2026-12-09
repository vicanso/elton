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

package elton

import (
	"bytes"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/vicanso/hes"
)

// SSEEvent represents a single Server-Sent Event frame.
type SSEEvent struct {
	ID    string
	Event string
	Data  string
	Retry int
}

// SSEWriter streams Server-Sent Events directly to the underlying http.ResponseWriter.
type SSEWriter struct {
	w   http.ResponseWriter
	rc  *http.ResponseController
	ctx *Context
	buf bytes.Buffer
	mu  sync.Mutex
}

// SSE initializes a Server-Sent Events stream on the response, marks Committed true,
// writes the 200 OK headers, and flushes immediately.
func (c *Context) SSE() (*SSEWriter, error) {
	if c.Response == nil {
		return nil, hes.New("response writer is nil",
			hes.WithStatus(http.StatusInternalServerError),
			hes.WithCategory(ErrCategory),
			hes.WithException())
	}
	c.SetHeader(HeaderContentType, MIMETextEventStream)
	c.SetHeader(HeaderCacheControl, "no-cache")
	c.SetHeader("Connection", "keep-alive")
	c.StatusCode = http.StatusOK
	c.Committed = true
	c.Response.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(c.Response)
	if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return nil, err
	}
	return &SSEWriter{
		w:   c.Response,
		rc:  rc,
		ctx: c,
	}, nil
}

func writeSSEHeaderLine(buf *bytes.Buffer, key, value string) {
	buf.WriteString(key)
	buf.WriteString(": ")
	for i := 0; i < len(value); i++ {
		if value[i] == '\r' || value[i] == '\n' {
			continue
		}
		buf.WriteByte(value[i])
	}
	buf.WriteByte('\n')
}

func writeSSEPrefixedLines(buf *bytes.Buffer, prefix, text string) {
	rest := text
	for {
		line, after, hasNL := strings.Cut(rest, "\n")
		line = strings.TrimSuffix(line, "\r")
		buf.WriteString(prefix)
		buf.WriteString(line)
		buf.WriteByte('\n')
		if !hasNL {
			break
		}
		rest = after
	}
}

// Send formats and flushes an SSEEvent to the client.
func (s *SSEWriter) Send(ev SSEEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.buf.Reset()
	if ev.ID != "" {
		writeSSEHeaderLine(&s.buf, "id", ev.ID)
	}
	if ev.Event != "" {
		writeSSEHeaderLine(&s.buf, "event", ev.Event)
	}
	if ev.Retry > 0 {
		s.buf.WriteString("retry: ")
		s.buf.WriteString(strconv.Itoa(ev.Retry))
		s.buf.WriteByte('\n')
	}
	writeSSEPrefixedLines(&s.buf, "data: ", ev.Data)
	s.buf.WriteByte('\n')

	n, err := s.w.Write(s.buf.Bytes())
	if s.ctx != nil {
		s.ctx.AddWrittenBytes(int64(n))
	}
	if err != nil {
		return err
	}
	return s.flushLocked()
}

// SendData sends a plain data-only SSE event and flushes.
func (s *SSEWriter) SendData(data string) error {
	return s.Send(SSEEvent{Data: data})
}

// SendJSON serializes v as JSON and sends it as an SSE event.
func (s *SSEWriter) SendJSON(event string, v any) error {
	raw, err := jsonv2.Marshal(v)
	if err != nil {
		return hes.Wrap(err, hes.WithCategory(ErrCategory))
	}
	return s.Send(SSEEvent{
		Event: event,
		Data:  string(raw),
	})
}

// Comment sends an SSE comment line (e.g., for keepalive heartbeats) and flushes.
func (s *SSEWriter) Comment(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.buf.Reset()
	writeSSEPrefixedLines(&s.buf, ": ", text)
	s.buf.WriteByte('\n')
	n, err := s.w.Write(s.buf.Bytes())
	if s.ctx != nil {
		s.ctx.AddWrittenBytes(int64(n))
	}
	if err != nil {
		return err
	}
	return s.flushLocked()
}

// Flush flushes buffered bytes to the underlying response writer.
func (s *SSEWriter) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

func (s *SSEWriter) flushLocked() error {
	if s.rc == nil {
		return nil
	}
	if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}
