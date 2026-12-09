// MIT License

// Copyright (c) 2020 Tree Xie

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
	jsonv2 "encoding/json/v2"
	"io"
	"net/http"
	"net/textproto"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

var canonHeaderContentType = textproto.CanonicalMIMEHeaderKey(elton.HeaderContentType)

type (
	// ResponderConfig responder config
	ResponderConfig struct {
		Skipper elton.Skipper
		// Marshal custom marshal function; when nil, encoding/json/v2 MarshalWrite is used
		Marshal func(v any) ([]byte, error)
		// Options configures Go 1.27 encoding/json/v2 & jsontext options when Marshal is nil
		Options []jsonv2.Options
		// Stream streams structured JSON directly to Response/Compressor via io.WriterTo
		// without buffering an intermediate BodyBuffer (when Marshal is nil)
		Stream bool
		// ContentType response's content type
		ContentType string
	}
)

type countingWriter struct {
	w io.Writer
	n int64
}

func (cw *countingWriter) Write(p []byte) (int, error) {
	n, err := cw.w.Write(p)
	cw.n += int64(n)
	return n, err
}

type jsonStreamBody struct {
	data    any
	opts    jsonv2.Options
	hasOpts bool
}

func (s *jsonStreamBody) WriteTo(w io.Writer) (int64, error) {
	cw := countingWriter{w: w}
	var err error
	if s.hasOpts {
		err = jsonv2.MarshalWrite(&cw, s.data, s.opts)
	} else {
		err = jsonv2.MarshalWrite(&cw, s.data)
	}
	return cw.n, err
}

const (
	// ErrResponderCategory responder error category
	ErrResponderCategory = "elton-responder"
)

var (
	// ErrInvalidResponse invalid response(body an status is nil)
	ErrInvalidResponse = &hes.Error{
		Exception:  true,
		StatusCode: 500,
		Message:    "invalid response",
		Category:   ErrResponderCategory,
	}
)

// NewDefaultResponder returns a new default responder middleware, using Go 1.27 encoding/json/v2 MarshalWrite and application/json.
func NewDefaultResponder() elton.Handler {
	return NewResponder(ResponderConfig{})
}

// NewResponder returns a new responder middleware.
// When Marshal is nil, it uses Go 1.27 encoding/json/v2 streaming encoder (MarshalWrite).
// If will use application/json as default content type.
func NewResponder(config ResponderConfig) elton.Handler {
	skipper := getSkipper(config.Skipper)
	customMarshal := config.Marshal
	contentType := config.ContentType
	if contentType == "" {
		contentType = elton.MIMEApplicationJSON
	}
	hasOpts := len(config.Options) > 0
	var joinedOpts jsonv2.Options
	if hasOpts {
		joinedOpts = jsonv2.JoinOptions(config.Options...)
	}
	streamMode := config.Stream && customMarshal == nil

	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		err := c.Next()
		if err != nil {
			return err
		}
		// 如果已设置了BodyBuffer，则已生成好响应数据，跳过
		// 如果设置为commit，则表示其响应数据已处理
		if c.BodyBuffer != nil || c.Committed {
			return nil
		}

		if c.StatusCode == 0 && c.Body == nil {
			// 如果status code 与 body 都为空，则为非法响应
			return ErrInvalidResponse
		}
		// 如果body是reader或WriterTo流，则跳过
		if c.IsReaderBody() {
			return nil
		}
		if _, ok := c.Body.(io.WriterTo); ok {
			return nil
		}

		// 判断是否已设置响应头的Content-Type
		respHdr := c.Header()
		hadContentType := len(respHdr[canonHeaderContentType]) > 0 && respHdr[canonHeaderContentType][0] != ""

		if c.Body != nil {
			switch data := c.Body.(type) {
			case string:
				if !hadContentType {
					respHdr[canonHeaderContentType] = []string{elton.MIMETextPlain}
				}
				if len(data) != 0 {
					c.AcquireBodyBuffer().WriteString(data)
				}
			case []byte:
				if !hadContentType {
					respHdr[canonHeaderContentType] = []string{elton.MIMEBinary}
				}
				if len(data) != 0 {
					c.AcquireBodyBuffer().Write(data)
				}
			default:
				if customMarshal == nil {
					if streamMode {
						c.Body = &jsonStreamBody{
							data:    data,
							opts:    joinedOpts,
							hasOpts: hasOpts,
						}
					} else {
						buf := c.AcquireBodyBuffer()
						var e error
						if hasOpts {
							e = encodeJSON(buf, data, joinedOpts)
						} else {
							e = encodeJSON(buf, data)
						}
						if e != nil {
							c.BodyBuffer = nil
							// hes.Wrap 对非 hes 错误默认 500 + Exception
							return hes.Wrap(e, hes.WithCategory(ErrResponderCategory))
						}
						if buf.Len() == 0 {
							c.BodyBuffer = nil
						}
					}
				} else {
					raw, e := customMarshal(data)
					if e != nil {
						return hes.Wrap(e, hes.WithCategory(ErrResponderCategory))
					}
					if len(raw) != 0 {
						c.AcquireBodyBuffer().Write(raw)
					}
				}
				if !hadContentType {
					respHdr[canonHeaderContentType] = []string{contentType}
				}
			}
		}

		statusCode := c.StatusCode
		if statusCode == 0 {
			statusCode = http.StatusOK
		}
		c.StatusCode = statusCode
		return nil
	}
}
