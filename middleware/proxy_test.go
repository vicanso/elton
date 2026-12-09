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
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

func TestNoTargetPanic(t *testing.T) {
	assert := assert.New(t)
	defer func() {
		r := recover()
		assert.Equal(ErrProxyNoTargetFunction, r.(error))
	}()
	NewProxy(ProxyConfig{})
}

func TestInvalidRewrite(t *testing.T) {
	assert := assert.New(t)
	defer func() {
		r := recover()
		assert.NotNil(r.(error))
	}()
	target, _ := url.Parse("https://github.com")
	NewProxy(ProxyConfig{
		Target: target,
		Rewrites: []string{
			"/(d/:a",
		},
	})
}

func TestGenerateRewrites(t *testing.T) {
	assert := assert.New(t)

	// SplitN：replacement 可含 ':'
	regs, err := generateRewrites([]string{
		"a:b:c",
	})
	assert.Nil(err)
	assert.Equal(1, len(regs))
	assert.Equal("b:c", regs[0].Value)

	// 缺少分隔符：报错（不再静默跳过）
	regs, err = generateRewrites([]string{
		"nocolon",
	})
	assert.NotNil(err)
	assert.Nil(regs)

	// 空 pattern：报错
	regs, err = generateRewrites([]string{
		":/only-replacement",
	})
	assert.NotNil(err)
	assert.Nil(regs)

	// 非法正则：报错
	regs, err = generateRewrites([]string{
		"/(d/:a",
	})
	assert.NotNil(err)
	assert.Nil(regs)

	// 正常规则
	regs, err = generateRewrites([]string{
		"/api/*:/$1",
	})
	assert.Nil(err)
	assert.Equal(1, len(regs))
	assert.Equal("/$1", regs[0].Value)
}

func newServer() (net.Listener, *url.URL) {
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		panic(err)
	}

	e := elton.New()

	e.GET("/", func(c *elton.Context) error {
		c.BodyBuffer = bytes.NewBufferString(c.Request.Host)
		return nil
	})
	go func() {
		_ = e.Server.Serve(l)
	}()
	time.Sleep(10 * time.Millisecond)
	target, _ := url.Parse("http://" + l.Addr().String())
	return l, target
}

func TestProxy(t *testing.T) {
	// 使用target picker方法来获取target
	l, target := newServer()
	defer func() {
		_ = l.Close()
	}()
	assert := assert.New(t)

	skipErr := errors.New("skip error")
	// next直接返回skip error，用于判断是否执行了next
	next := func() error {
		return skipErr
	}
	proxyDoneKey := "_proxyDone"

	tests := []struct {
		newContext func() *elton.Context
		fn         elton.Handler
		err        error
		result     *bytes.Buffer
		statusCode int
		target     string
		proxyDone  bool
	}{
		// target pick fail
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "http://127.0.0.1/", nil)
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				return c
			},
			fn: NewProxy(ProxyConfig{
				TargetPicker: func(c *elton.Context) (*url.URL, ProxyDone, error) {
					return nil, nil, errors.New("abcd")
				},
				Host:      "www.baidu.com",
				Transport: &http.Transport{},
			}),
			err: errors.New("abcd"),
		},
		// no match target
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "http://127.0.0.1/", nil)
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				return c
			},
			fn: NewProxy(ProxyConfig{
				TargetPicker: func(c *elton.Context) (*url.URL, ProxyDone, error) {
					return nil, nil, nil
				},
				Host:      "www.baidu.com",
				Transport: &http.Transport{},
			}),
			err: ErrProxyTargetIsNil,
		},
		// proxy request fail
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "http://127.0.0.1/", nil)
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.Next = func() error {
					return nil
				}
				return c
			},
			fn: NewProxy(ProxyConfig{
				TargetPicker: func(c *elton.Context) (*url.URL, ProxyDone, error) {
					target, _ := url.Parse("https://127.0.0.1")
					return target, nil, nil
				},
				Transport: &http.Transport{},
			}),
			err: &hes.Error{
				Category:   ErrProxyCategory,
				StatusCode: http.StatusBadGateway,
				Message:    "dial tcp 127.0.0.1:443: connect: connection refused",
				Exception:  true,
			},
			target: "https://127.0.0.1",
		},
		// proxy target with done(success)
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "http://127.0.0.1/", nil)
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.Next = next
				return c
			},
			// proxy中有done的处理，主要用于选择target时使用最少连接数的处理
			fn: NewProxy(ProxyConfig{
				Target:    target,
				Host:      "www.baidu.com",
				Transport: &http.Transport{},
				Done: func(c *elton.Context) {
					c.Set(proxyDoneKey, true)
				},
			}),
			target:     target.String(),
			result:     bytes.NewBufferString("www.baidu.com"),
			statusCode: 200,
			proxyDone:  true,
			err:        skipErr,
		},
		// normal(success)
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "http://127.0.0.1/", nil)
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.Next = next
				return c
			},
			fn: NewProxy(ProxyConfig{
				TargetPicker: func(c *elton.Context) (*url.URL, ProxyDone, error) {
					return target, func(_ *elton.Context) {
						c.Set(proxyDoneKey, true)
					}, nil
				},
				Host:      "www.baidu.com",
				Transport: &http.Transport{},
			}),
			target:     target.String(),
			err:        skipErr,
			result:     bytes.NewBufferString("www.baidu.com"),
			statusCode: 200,
			proxyDone:  true,
		},
		// rewrite(success)
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "http://127.0.0.1/api/", nil)
				resp := httptest.NewRecorder()
				c := elton.NewContext(resp, req)
				c.Next = next
				return c
			},
			fn: NewProxy(ProxyConfig{
				Target:    target,
				Host:      "github.com",
				Transport: &http.Transport{},
				Rewrites: []string{
					"/api/*:/$1",
				},
			}),
			target:     target.String(),
			err:        skipErr,
			result:     bytes.NewBufferString("github.com"),
			statusCode: 200,
		},
	}
	for _, tt := range tests {
		c := tt.newContext()
		err := tt.fn(c)
		if err != nil || tt.err != nil {
			assert.Equal(tt.err.Error(), err.Error())
		}
		assert.Equal(tt.statusCode, c.StatusCode)
		assert.Equal(tt.target, elton.GetContextValue[string](c, ProxyTargetKey))
		assert.Equal(tt.proxyDone, elton.GetContextValue[bool](c, proxyDoneKey))
		assert.Equal(tt.result, c.BodyBuffer)
	}

	t.Run("Stream mode, FlushInterval, error propagation, X-Forwarded headers, and req untouched", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", elton.MIMETextEventStream)
			w.Header().Set("X-Up-Path", r.URL.Path)
			w.Header().Set("X-Up-Host", r.Host)
			w.Header().Set("X-Fwd-Proto", r.Header.Get("X-Forwarded-Proto"))
			w.Header().Set("X-Fwd-Host", r.Header.Get("X-Forwarded-Host"))
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte("chunk1-"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			_, _ = w.Write([]byte("chunk2"))
		}))
		defer upstream.Close()
		upURL, err := url.Parse(upstream.URL)
		assert.Nil(err)

		e := elton.NewWithoutServer()
		var outerStatus int
		var outerBytes int64
		e.Use(func(c *elton.Context) error {
			err := c.Next()
			outerStatus = c.StatusCode
			outerBytes = c.WrittenBytes()
			return err
		})
		e.Use(NewError(ErrorConfig{ResponseType: "json"}))
		e.GET("/api/{rest...}", NewProxy(ProxyConfig{
			Target:        upURL,
			Stream:        true,
			FlushInterval: -1,
			Rewrites:      []string{"/api/*:/v2/$1"},
		}))

		req := httptest.NewRequest(http.MethodGet, "http://client.example/api/events", nil)
		origPath := req.URL.Path
		origHost := req.Host
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)

		assert.Equal(http.StatusAccepted, resp.Code)
		assert.Equal(http.StatusAccepted, outerStatus)
		assert.Equal("chunk1-chunk2", resp.Body.String())
		assert.Equal(int64(len("chunk1-chunk2")), outerBytes)
		assert.Equal("/v2/events", resp.Header().Get("X-Up-Path"))
		assert.Equal(upURL.Host, resp.Header().Get("X-Up-Host"))
		assert.Equal("http", resp.Header().Get("X-Fwd-Proto"))
		assert.Equal("client.example", resp.Header().Get("X-Fwd-Host"))
		// ReverseProxy.Rewrite must never mutate inbound c.Request fields
		assert.Equal(origPath, req.URL.Path)
		assert.Equal(origHost, req.Host)

		// Upstream error in Stream mode leaves Committed == false and returns 502 via onion error chain
		deadURL, _ := url.Parse("http://127.0.0.1:1")
		streamFail := NewProxy(ProxyConfig{
			Target:   deadURL,
			Stream:   true,
			Rewrites: []string{"/api/*:/v2/$1"},
		})
		reqFail := httptest.NewRequest(http.MethodGet, "http://client.example/api/fail", nil)
		cFail := elton.NewContext(httptest.NewRecorder(), reqFail)
		cFail.Next = func() error { return nil }
		proxyErr := streamFail(cFail)
		assert.NotNil(proxyErr)
		assert.False(cFail.Committed)
		he, ok := hes.As(proxyErr)
		assert.True(ok)
		assert.Equal(http.StatusBadGateway, he.StatusCode)
		assert.Equal("/api/fail", reqFail.URL.Path)

		// proxyStreamWriter Unwrap and default 200 StatusCode on direct Write
		rec := httptest.NewRecorder()
		cSW := elton.NewContext(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		sw := &proxyStreamWriter{ResponseWriter: rec, ctx: cSW}
		assert.Equal(rec, sw.Unwrap())
		n, wErr := sw.Write([]byte("abc"))
		assert.Nil(wErr)
		assert.Equal(3, n)
		assert.Equal(http.StatusOK, cSW.StatusCode)
		assert.True(cSW.Committed)
		assert.Equal(int64(3), cSW.WrittenBytes())
	})

}

func BenchmarkProxy(b *testing.B) {
	// 使用target picker方法来获取target
	l, target := newServer()
	defer func() {
		_ = l.Close()
	}()

	next := func() error {
		return nil
	}
	fn := NewProxy(ProxyConfig{
		Target: target,
		Host:   "github.com",
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
				DualStack: true,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          500,
			MaxIdleConnsPerHost:   50,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
		Rewrites: []string{
			"/api/*:/$1",
		},
	})
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest("GET", "http://127.0.0.1/api/", nil)
		resp := httptest.NewRecorder()
		c := elton.NewContext(resp, req)
		c.Next = next
		err := fn(c)
		if err != nil {
			panic(err)
		}

	}
}
