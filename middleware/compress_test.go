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
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
)

type testCompressor struct{}

func (t *testCompressor) Accept(c *elton.Context, bodySize int) (acceptable bool, encoding string) {
	return AcceptEncoding(c, "test")
}

func (t *testCompressor) Compress(buf []byte, levels ...int) (*bytes.Buffer, error) {
	return bytes.NewBufferString("abcd"), nil
}

func (t *testCompressor) Pipe(c *elton.Context) error {
	return nil
}

// randomString get random string
func randomString(n int) string {
	b := make([]byte, n)
	_, err := rand.Read(b)
	if err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func TestAcceptEncoding(t *testing.T) {
	assert := assert.New(t)
	req := httptest.NewRequest("GET", "/", nil)
	c := elton.NewContext(nil, req)
	acceptable, encoding := AcceptEncoding(c, elton.Gzip)
	assert.False(acceptable)
	assert.Empty(encoding)

	c.SetRequestHeader(elton.HeaderAcceptEncoding, elton.Gzip)
	acceptable, encoding = AcceptEncoding(c, elton.Gzip)
	assert.True(acceptable)
	assert.Equal(elton.Gzip, encoding)
}

func TestNewCompressConfig(t *testing.T) {
	assert := assert.New(t)
	conf := NewCompressConfig()
	assert.Empty(conf.Compressors)

	gzipCompressor := new(GzipCompressor)
	conf = NewCompressConfig(gzipCompressor)
	assert.Equal(1, len(conf.Compressors))
	assert.Equal(gzipCompressor, conf.Compressors[0])
}

func TestCompressMiddleware(t *testing.T) {
	assert := assert.New(t)
	defaultCompress := NewDefaultCompress()
	next := func() error {
		return nil
	}
	randomData := randomString(4096)
	htmlData := "<html><body>" + randomString(8192) + "</body></html>"
	htmlGzip, _ := (&GzipCompressor{}).Compress([]byte(htmlData))

	compressCount := int32(0)

	customCompress := NewCompress(CompressConfig{
		Compressors: []Compressor{
			new(testCompressor),
		},
		DynamicLevel: func(c *elton.Context, bodySize int, encoding string) int {
			// 不指定压缩级别
			return IgnoreCompression
		},
		OnBeforeCompress: func(c *elton.Context) error {
			atomic.AddInt32(&compressCount, 1)
			return nil
		},
	})

	tests := []struct {
		newContext func() *elton.Context
		fn         elton.Handler
		err        error
		result     []byte
		encoding   string
		etag       string
	}{
		// committed true
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/", nil)
				c := elton.NewContext(httptest.NewRecorder(), req)
				c.Next = next
				c.Committed = true
				return c
			},
			fn: defaultCompress,
		},
		// no body
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/", nil)
				c := elton.NewContext(httptest.NewRecorder(), req)
				c.Next = next
				return c
			},
			fn: defaultCompress,
		},
		// error
		{
			newContext: func() *elton.Context {
				c := elton.NewContext(httptest.NewRecorder(), nil)
				customErr := errors.New("abccd")
				c.Next = func() error {
					return customErr
				}
				return c
			},
			fn:  defaultCompress,
			err: errors.New("abccd"),
		},
		// already encoding
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/users/me", nil)
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				body := bytes.NewBufferString(randomData)
				c.BodyBuffer = body
				c.SetHeader(elton.HeaderContentEncoding, "custom encoding")
				c.Next = next
				return c
			},
			fn:       defaultCompress,
			result:   []byte(randomData),
			encoding: "custom encoding",
		},
		// data size is less the compress min length
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/users/me", nil)
				req.Header.Set(elton.HeaderAcceptEncoding, "gzip")
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				body := bytes.NewBufferString("abcd")
				c.BodyBuffer = body
				c.SetHeader(elton.HeaderContentType, "text/plain")
				c.Next = next
				return c
			},
			fn:     defaultCompress,
			result: []byte("abcd"),
		},
		// content type is not match
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/users/me", nil)
				req.Header.Set(elton.HeaderAcceptEncoding, "gzip")
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.SetHeader(elton.HeaderContentType, "image/jpeg")
				body := bytes.NewBufferString(randomData)
				c.BodyBuffer = body
				c.Next = next
				return c
			},
			fn:     defaultCompress,
			result: []byte(randomData),
		},
		// request not accept encoding
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/users/me", nil)
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.SetHeader(elton.HeaderContentType, "text/html")
				body := bytes.NewBufferString(randomData)
				c.BodyBuffer = body
				c.Next = next
				return c
			},
			fn:     defaultCompress,
			result: []byte(randomData),
		},
		// custom compress
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/users/me", nil)
				req.Header.Set("Accept-Encoding", "gzip, deflate, test")
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.SetHeader(elton.HeaderContentType, "text/html")
				c.BodyBuffer = bytes.NewBufferString("<html><body>" + randomString(8192) + "</body></html>")
				c.Next = next
				return c
			},
			fn:       customCompress,
			result:   []byte("abcd"),
			encoding: "test",
		},
		// update etag
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/users/me", nil)
				req.Header.Set("Accept-Encoding", "gzip")
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.SetHeader(elton.HeaderContentType, "text/html")
				c.SetHeader(elton.HeaderETag, "123")
				c.BodyBuffer = bytes.NewBufferString(htmlData)
				c.Next = next
				return c
			},
			fn:       defaultCompress,
			result:   htmlGzip.Bytes(),
			encoding: "gzip",
			etag:     "W/123",
		},
		// reader pipe
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/users/me", nil)
				req.Header.Set(elton.HeaderAcceptEncoding, "gzip")
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.SetHeader(elton.HeaderContentType, "text/html")
				c.Next = func() error {
					return nil
				}
				body := bytes.NewBufferString(htmlData)
				c.Body = body
				c.Next = next
				return c
			},
			fn:       defaultCompress,
			encoding: "gzip",
		},
		// compress html
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/users/me", nil)
				req.Header.Set(elton.HeaderAcceptEncoding, "gzip")
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.SetHeader(elton.HeaderContentType, "text/html")
				c.Next = func() error {
					return nil
				}
				c.BodyBuffer = bytes.NewBufferString(htmlData)
				c.Next = next
				return c
			},
			fn:       defaultCompress,
			encoding: "gzip",
			result:   htmlGzip.Bytes(),
		},
	}
	for _, tt := range tests {
		c := tt.newContext()
		err := tt.fn(c)
		assert.Equal(tt.err, err)
		assert.Equal(tt.encoding, c.GetHeader(elton.HeaderContentEncoding))
		assert.Equal(tt.etag, c.GetHeader(elton.HeaderETag))
		if tt.result == nil {
			assert.Nil(c.BodyBuffer)
		} else {
			assert.Equal(tt.result, c.BodyBuffer.Bytes())
		}
	}
	assert.Equal(int32(1), compressCount)
}

type failCompressCompressor struct{}

func (f *failCompressCompressor) Accept(c *elton.Context, _ int) (bool, string) {
	return AcceptEncoding(c, "failc")
}

func (f *failCompressCompressor) Compress(_ []byte, _ ...int) (*bytes.Buffer, error) {
	return nil, errors.New("compress failed")
}

func (f *failCompressCompressor) Pipe(_ *elton.Context) error {
	return errors.New("pipe failed")
}

type customTokenCompressor struct{}

func (ct *customTokenCompressor) Accept(_ *elton.Context, _ int) (bool, string) {
	return true, "x-custom"
}

func (ct *customTokenCompressor) Compress(_ []byte, _ ...int) (*bytes.Buffer, error) {
	return bytes.NewBufferString("custom"), nil
}

func (ct *customTokenCompressor) Pipe(_ *elton.Context) error {
	return nil
}

func TestCompressQualityNegotiationAndErrors(t *testing.T) {
	assert := assert.New(t)

	// RFC 9110 q-value unit tests
	qCases := []struct {
		header   string
		encoding string
		wantQ    float64
		wantOK   bool
	}{
		{"gzip;q=0", "gzip", 0, false},
		{"gzip;q=0.5, br;q=0.8", "br", 0.8, true},
		{"gzip;q=1.000", "gzip", 1.0, true},
		{"*;q=0.5, gzip;q=0", "gzip", 0, false},
		{"*;q=0.6", "zstd", 0.6, true},
		{"gzip;q=bad", "gzip", 0, false},
		{"gzip;foo=bar;q=0.25", "gzip", 0.25, true},
		{"gzip;q=1.5", "gzip", 0, false},
		{"gzip;q=1.0001", "gzip", 0, false},
		{"gzip;q=0.12a", "gzip", 0, false},
		{"gzip;q=2", "gzip", 0, false},
		{"gzip;q=", "gzip", 0, false},
		{"gzip;q=0.1234", "gzip", 0, false},
		{" , ;q=0.5, br", "br", 1.0, true},
		{"gzip", "", 0, false},
	}
	for _, tc := range qCases {
		q, ok := parseAcceptEncodingQuality(tc.header, tc.encoding)
		assert.Equal(tc.wantOK, ok, tc.header)
		if tc.wantOK {
			assert.InDelta(tc.wantQ, q, 1e-9, tc.header)
		}
	}

	// Empty Compressors panics
	assert.Panics(func() {
		NewCompress(CompressConfig{})
	})

	// Multi-compressor chooses higher q (br q=0.9 beats zstd q=0.3 even if zstd is listed first)
	data := []byte(randomString(4096))
	multiFn := NewCompress(NewCompressConfig(
		&ZstdCompressor{MinLength: 16},
		&BrCompressor{MinLength: 16},
		&GzipCompressor{MinLength: 16},
	))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(elton.HeaderAcceptEncoding, "zstd;q=0.3, br;q=0.9, gzip;q=0.5")
	c := elton.NewContext(httptest.NewRecorder(), req)
	c.SetHeader(elton.HeaderContentType, "application/json")
	c.BodyBuffer = bytes.NewBuffer(data)
	c.Next = func() error { return nil }
	assert.Nil(multiFn(c))
	assert.Equal(elton.Br, c.GetHeader(elton.HeaderContentEncoding))

	// When no compressor matches in multi-compressor mode, body remains uncompressed
	reqNone := httptest.NewRequest(http.MethodGet, "/", nil)
	reqNone.Header.Set(elton.HeaderAcceptEncoding, "deflate")
	cNone := elton.NewContext(httptest.NewRecorder(), reqNone)
	cNone.SetHeader(elton.HeaderContentType, "application/json")
	cNone.BodyBuffer = bytes.NewBuffer(data)
	cNone.Next = func() error { return nil }
	assert.Nil(multiFn(cNone))
	assert.Empty(cNone.GetHeader(elton.HeaderContentEncoding))

	// Custom Checker & OnBeforeCompress error & Compress error emitting
	e := elton.NewWithoutServer()
	var emitted error
	e.OnError(func(_ *elton.Context, err error) {
		emitted = err
	})
	e.Use(NewCompress(CompressConfig{
		Checker:     regexp.MustCompile(`application/custom`),
		Compressors: []Compressor{&failCompressCompressor{}},
	}))
	e.GET("/non-match", func(c *elton.Context) error {
		c.SetHeader(elton.HeaderContentType, "text/plain")
		c.BodyBuffer = bytes.NewBuffer(data)
		return nil
	})
	e.GET("/fail-comp", func(c *elton.Context) error {
		c.SetHeader(elton.HeaderContentType, "application/custom")
		c.BodyBuffer = bytes.NewBuffer(data)
		return nil
	})
	e.GET("/fail-pipe", func(c *elton.Context) error {
		c.SetHeader(elton.HeaderContentType, "application/custom")
		c.Body = bytes.NewReader(data)
		return nil
	})

	resp := httptest.NewRecorder()
	reqSkip := httptest.NewRequest(http.MethodGet, "/non-match", nil)
	reqSkip.Header.Set(elton.HeaderAcceptEncoding, "failc")
	e.ServeHTTP(resp, reqSkip)
	assert.Equal(http.StatusOK, resp.Code)
	assert.Empty(resp.Header().Get(elton.HeaderContentEncoding))

	resp = httptest.NewRecorder()
	reqFC := httptest.NewRequest(http.MethodGet, "/fail-comp", nil)
	reqFC.Header.Set(elton.HeaderAcceptEncoding, "failc")
	e.ServeHTTP(resp, reqFC)
	assert.EqualError(emitted, "compress failed")

	resp = httptest.NewRecorder()
	reqFP := httptest.NewRequest(http.MethodGet, "/fail-pipe", nil)
	reqFP.Header.Set(elton.HeaderAcceptEncoding, "failc")
	e.ServeHTTP(resp, reqFP)
	assert.Equal(http.StatusInternalServerError, resp.Code)

	// OnBeforeCompress error propagation & customTokenCompressor fallback q=1.0
	fnBeforeErr := NewCompress(CompressConfig{
		Compressors: []Compressor{&GzipCompressor{MinLength: 1}, &customTokenCompressor{}},
		OnBeforeCompress: func(_ *elton.Context) error {
			return errors.New("before boom")
		},
	})
	cBE := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	cBE.SetHeader(elton.HeaderContentType, "text/plain")
	cBE.BodyBuffer = bytes.NewBufferString("hello")
	cBE.Next = func() error { return nil }
	assert.EqualError(fnBeforeErr(cBE), "before boom")

	fnCustomMulti := NewCompress(NewCompressConfig(&GzipCompressor{MinLength: 10000}, &customTokenCompressor{}))
	cCM := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	cCM.SetHeader(elton.HeaderContentType, "text/plain")
	cCM.BodyBuffer = bytes.NewBufferString("hello")
	cCM.Next = func() error { return nil }
	assert.Nil(fnCustomMulti(cCM))
	assert.Equal("x-custom", cCM.GetHeader(elton.HeaderContentEncoding))

	// Streaming Pipe compression populates Context.WrittenBytes accurately
	ePipe := elton.NewWithoutServer()
	var pipeBytes int64
	ePipe.Use(func(c *elton.Context) error {
		err := c.Next()
		pipeBytes = c.WrittenBytes()
		return err
	})
	ePipe.Use(NewDefaultCompress())
	ePipe.GET("/pipe", func(c *elton.Context) error {
		c.SetHeader(elton.HeaderContentType, "application/json")
		c.Body = bytes.NewReader(data)
		return nil
	})
	reqPipe := httptest.NewRequest(http.MethodGet, "/pipe", nil)
	reqPipe.Header.Set(elton.HeaderAcceptEncoding, elton.Gzip)
	respPipe := httptest.NewRecorder()
	ePipe.ServeHTTP(respPipe, reqPipe)
	assert.Equal(elton.Gzip, respPipe.Header().Get(elton.HeaderContentEncoding))
	assert.Equal(int64(respPipe.Body.Len()), pipeBytes)
	assert.Greater(pipeBytes, int64(0))

	// countingResponseWriter.Unwrap
	origRec := httptest.NewRecorder()
	cw := &countingResponseWriter{ResponseWriter: origRec, ctx: elton.NewContext(origRec, nil)}
	assert.Equal(origRec, cw.Unwrap())
}
