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
	"bytes"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

func TestResponder(t *testing.T) {
	assert := assert.New(t)
	skipErr := errors.New("skip error")
	// next直接返回skip error，用于判断是否执行了next
	next := func() error {
		return skipErr
	}

	defaultResponder := NewDefaultResponder()

	tests := []struct {
		newContext  func() *elton.Context
		fn          elton.Handler
		err         error
		checkErr    func(error)
		result      *bytes.Buffer
		statusCode  int
		contentType string
	}{
		// skip
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Committed = true
				c.Next = next
				return c
			},
			err: skipErr,
		},
		// committed(skip after next)
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Next = func() error {
					// 如果设置为commit，则表示其响应数据已处理
					c.Committed = true
					return nil
				}
				return c
			},
		},
		// response error
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Next = next
				return c
			},
			err: skipErr,
		},
		// already set response
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Next = func() error {
					c.BodyBuffer = bytes.NewBuffer([]byte("abc"))
					return nil
				}
				return c
			},
			result: bytes.NewBuffer([]byte("abc")),
		},
		// response invalid
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Next = func() error {
					return nil
				}
				return c
			},
			err: ErrInvalidResponse,
		},
		// marshal fail
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Body = func() {}
				c.Next = func() error {
					return nil
				}
				return c
			},
			checkErr: func(err error) {
				he, ok := hes.As(err)
				assert.True(ok)
				assert.Equal(http.StatusInternalServerError, he.StatusCode)
				assert.Equal(ErrResponderCategory, he.Category)
				assert.True(he.Exception)
				var semErr *jsonv2.SemanticError
				assert.True(errors.As(err, &semErr))
				assert.Contains(he.Message, "marshal from Go func()")
			},
		},
		// response string
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Body = "abc"
				c.Next = func() error {
					return nil
				}
				return c
			},
			result:      bytes.NewBufferString("abc"),
			statusCode:  200,
			contentType: "text/plain; charset=utf-8",
		},
		// response byte
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Body = []byte("abc")
				c.Next = func() error {
					return nil
				}
				return c
			},
			result:      bytes.NewBufferString("abc"),
			statusCode:  200,
			contentType: "application/octet-stream",
		},
		// response with custom content type
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Body = []byte("abc")
				c.SetHeader(elton.HeaderContentType, "t")
				c.Next = func() error {
					return nil
				}
				return c
			},
			result:      bytes.NewBufferString("abc"),
			statusCode:  200,
			contentType: "t",
		},
		// response struct
		{
			newContext: func() *elton.Context {
				type T struct {
					Name string `json:"name,omitempty"`
				}
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Body = &T{
					Name: "tree.xie",
				}
				c.Next = func() error {
					return nil
				}
				return c
			},
			result:      bytes.NewBufferString(`{"name":"tree.xie"}`),
			statusCode:  200,
			contentType: "application/json; charset=utf-8",
		},
		// response reader
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.Body = bytes.NewReader([]byte("abcd"))
				c.Next = func() error {
					return nil
				}
				return c
			},
		},
		// no content
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				c.StatusCode = http.StatusNoContent
				c.Next = func() error {
					return nil
				}
				return c
			},
			statusCode: http.StatusNoContent,
		},
	}

	for _, tt := range tests {
		c := tt.newContext()
		err := defaultResponder(c)
		if tt.checkErr != nil {
			tt.checkErr(err)
		} else if err != nil || tt.err != nil {
			assert.Equal(tt.err.Error(), err.Error())
		}
		assert.Equal(tt.result, c.BodyBuffer)
		assert.Equal(tt.statusCode, c.StatusCode)
		assert.Equal(tt.contentType, c.GetHeader(elton.HeaderContentType))
	}
}

type customStreamStruct struct {
	Items []string
}

func (s customStreamStruct) MarshalJSONTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	if err := enc.WriteToken(jsontext.String("count")); err != nil {
		return err
	}
	if err := enc.WriteToken(jsontext.Int(int64(len(s.Items)))); err != nil {
		return err
	}
	if err := enc.WriteToken(jsontext.String("first")); err != nil {
		return err
	}
	first := ""
	if len(s.Items) > 0 {
		first = s.Items[0]
	}
	if err := enc.WriteToken(jsontext.String(first)); err != nil {
		return err
	}
	return enc.WriteToken(jsontext.EndObject)
}

type directWriterToBody struct {
	payload string
}

func (b directWriterToBody) WriteTo(w io.Writer) (int64, error) {
	n, err := io.WriteString(w, b.payload)
	return int64(n), err
}

func TestResponderJSONv2OptionsAndStream(t *testing.T) {
	assert := assert.New(t)

	t.Run("default json/v2 encodes nil slice as [] and supports custom Options", func(t *testing.T) {
		type payload struct {
			Items []int `json:"items"`
		}
		defResp := NewDefaultResponder()
		c1 := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		c1.Body = payload{}
		c1.Next = func() error { return nil }
		assert.Nil(defResp(c1))
		assert.Equal(`{"items":[]}`, c1.BodyBuffer.String())

		// With jsonv2 + jsontext options
		optResp := NewResponder(ResponderConfig{
			Options: []jsonv2.Options{
				jsonv2.FormatNilSliceAsNull(true),
				jsontext.WithIndent("  "),
			},
		})
		c2 := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		c2.Body = payload{}
		c2.Next = func() error { return nil }
		assert.Nil(optResp(c2))
		assert.Equal("{\n  \"items\": null\n}", c2.BodyBuffer.String())
	})

	t.Run("Responder Stream mode uses io.WriterTo with jsonv2.MarshalWrite", func(t *testing.T) {
		e := elton.NewWithoutServer()
		var emitted error
		e.OnError(func(_ *elton.Context, err error) {
			emitted = err
		})
		e.Use(NewResponder(ResponderConfig{
			Stream: true,
			Options: []jsonv2.Options{
				jsonv2.Deterministic(true),
			},
		}))

		e.GET("/map", func(c *elton.Context) error {
			c.StatusCode = http.StatusAccepted
			c.Body = map[string]int{"b": 2, "a": 1}
			return nil
		})
		e.GET("/marshaler-to", func(c *elton.Context) error {
			c.Body = customStreamStruct{Items: []string{"hello", "world"}}
			return nil
		})
		e.GET("/bad", func(c *elton.Context) error {
			c.Body = func() {}
			return nil
		})
		e.GET("/writer-to", func(c *elton.Context) error {
			c.SetHeader(elton.HeaderContentType, elton.MIMETextPlain)
			c.StatusCode = http.StatusOK
			c.Body = directWriterToBody{payload: "raw-writer-to"}
			return nil
		})

		// Deterministic streamed JSON map
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/map", nil))
		assert.Equal(http.StatusAccepted, resp.Code)
		assert.Equal(elton.MIMEApplicationJSON, resp.Header().Get(elton.HeaderContentType))
		assert.Equal(`{"a":1,"b":2}`, resp.Body.String())

		// MarshalerTo token-level zero-buffer stream
		respMT := httptest.NewRecorder()
		e.ServeHTTP(respMT, httptest.NewRequest(http.MethodGet, "/marshaler-to", nil))
		assert.Equal(http.StatusOK, respMT.Code)
		assert.Equal(`{"count":2,"first":"hello"}`, respMT.Body.String())

		// io.WriterTo already set on c.Body is passed through untouched by Responder
		respWT := httptest.NewRecorder()
		e.ServeHTTP(respWT, httptest.NewRequest(http.MethodGet, "/writer-to", nil))
		assert.Equal(http.StatusOK, respWT.Code)
		assert.Equal("raw-writer-to", respWT.Body.String())
		assert.Nil(emitted)

		// MarshalWrite error in WriteTo emits error
		respErr := httptest.NewRecorder()
		e.ServeHTTP(respErr, httptest.NewRequest(http.MethodGet, "/bad", nil))
		assert.NotNil(emitted)
		var semErr *jsonv2.SemanticError
		assert.True(errors.As(emitted, &semErr))
		assert.Contains(emitted.Error(), "marshal from Go func()")

		// Stream + Compress (no Options slice fast path)
		eComp := elton.NewWithoutServer()
		eComp.Use(NewDefaultCompress())
		eComp.Use(NewResponder(ResponderConfig{Stream: true}))
		eComp.GET("/gz", func(c *elton.Context) error {
			c.Body = map[string]string{"msg": strings.Repeat("stream-gzip-", 60)}
			return nil
		})
		reqGz := httptest.NewRequest(http.MethodGet, "/gz", nil)
		reqGz.Header.Set(elton.HeaderAcceptEncoding, elton.Gzip)
		respGz := httptest.NewRecorder()
		eComp.ServeHTTP(respGz, reqGz)
		assert.Equal(http.StatusOK, respGz.Code)
		assert.Equal(elton.Gzip, respGz.Header().Get(elton.HeaderContentEncoding))
		uncomp, err := GzipDecompress(respGz.Body.Bytes())
		assert.Nil(err)
		assert.Contains(uncomp.String(), "stream-gzip-")
	})
}
