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
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

const (
	// ErrProxyCategory proxy error category
	ErrProxyCategory = "elton-proxy"
	ProxyTargetKey   = "proxyTarget"
	// proxyErrorKey 保存当前请求的代理出错信息
	proxyErrorKey = "proxyError"
)

var (
	// ErrProxyTargetIsNil target is nil
	ErrProxyTargetIsNil = &hes.Error{
		Exception:  true,
		Message:    "target can not be nil",
		StatusCode: http.StatusBadRequest,
		Category:   ErrProxyCategory,
	}
	ErrProxyNoTargetFunction = errors.New("require target or target picker")
)

type (
	// ProxyDone http proxy done callback
	ProxyDone func(*elton.Context)
	// ProxyTargetPicker target picker function
	ProxyTargetPicker func(c *elton.Context) (*url.URL, ProxyDone, error)
	// ProxyConfig proxy config
	ProxyConfig struct {
		// Done proxy done callback
		Done         ProxyDone
		Target       *url.URL
		Rewrites     []string
		Host         string
		Transport    http.RoundTripper
		TargetPicker ProxyTargetPicker
		Skipper      elton.Skipper
		// Stream streams upstream response directly to c.Response (ideal for SSE, downloads, chunked streams)
		Stream bool
		// FlushInterval specifies flush interval when streaming responses (negative flushes immediately)
		FlushInterval time.Duration
	}

	rewriteRegexp struct {
		Regexp *regexp.Regexp
		Value  string
	}
)

// bufferPool buffer pool for proxy read response content
type bufferPool struct {
	pool sync.Pool
}

func newBufferPool(size int) *bufferPool {
	p := &bufferPool{}
	p.pool.New = func() any {
		buf := make([]byte, size)
		return &buf
	}
	return p
}

func (bp *bufferPool) Get() []byte {
	p := bp.pool.Get().(*[]byte)
	return *p
}
func (bp *bufferPool) Put(data []byte) {
	bp.pool.Put(&data)
}

func captureTokens(pattern *regexp.Regexp, input string) *strings.Replacer {
	groups := pattern.FindAllStringSubmatch(input, -1)
	if groups == nil {
		return nil
	}
	values := groups[0][1:]
	replace := make([]string, 2*len(values))
	for i, v := range values {
		j := 2 * i
		replace[j] = "$" + strconv.Itoa(i+1)
		replace[j+1] = v
	}
	return strings.NewReplacer(replace...)
}

func urlRewrite(rewrites []*rewriteRegexp, req *http.Request) {
	for _, rewrite := range rewrites {
		replacer := captureTokens(rewrite.Regexp, req.URL.Path)
		if replacer != nil {
			req.URL.Path = replacer.Replace(rewrite.Value)
		}
	}
}

// generateRewrites generate rewrites.
// Each rule is "pattern:replacement"; only the first ':' separates the two parts
// so replacement may itself contain ':' (e.g. scheme or port).
// Invalid rules (missing ':', empty pattern) return an error instead of being skipped.
func generateRewrites(arr []string) (rewrites []*rewriteRegexp, err error) {
	size := len(arr)
	if size == 0 {
		return
	}
	rewrites = make([]*rewriteRegexp, 0, size)

	for _, value := range arr {
		k, v, ok := strings.Cut(value, ":")
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid proxy rewrite rule %q, want pattern:replacement", value)
		}
		k = strings.ReplaceAll(k, "*", "(\\S*)")
		reg, e := regexp.Compile(k)
		if e != nil {
			return nil, e
		}
		rewrites = append(rewrites, &rewriteRegexp{
			Regexp: reg,
			Value:  v,
		})
	}
	return
}

type proxyStreamWriter struct {
	http.ResponseWriter
	ctx         *elton.Context
	wroteHeader bool
}

func (w *proxyStreamWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *proxyStreamWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.ctx.StatusCode = code
		w.ctx.Committed = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *proxyStreamWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.wroteHeader = true
		if w.ctx.StatusCode == 0 {
			w.ctx.StatusCode = http.StatusOK
		}
		w.ctx.Committed = true
	}
	n, err := w.ResponseWriter.Write(p)
	w.ctx.AddWrittenBytes(int64(n))
	return n, err
}

// newReverseProxy 创建reverse proxy，出错信息通过context传递，
// 保证并发请求间不会串写
func newReverseProxy(target *url.URL, rewrites []*rewriteRegexp, config *ProxyConfig, bufPool httputil.BufferPool) *httputil.ReverseProxy {
	hostOverride := config.Host
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			if len(rewrites) != 0 {
				urlRewrite(rewrites, pr.Out)
			}
			pr.SetURL(target)
			pr.SetXForwarded()
			if hostOverride != "" {
				pr.Out.Host = hostOverride
			}
		},
		Transport:     config.Transport,
		FlushInterval: config.FlushInterval,
		BufferPool:    bufPool,
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, e error) {
			he := hes.Wrap(e,
				hes.WithStatus(http.StatusBadGateway),
				hes.WithCategory(ErrProxyCategory),
				hes.WithException())
			switch v := rw.(type) {
			case *elton.Context:
				v.Set(proxyErrorKey, he)
			case *proxyStreamWriter:
				v.ctx.Set(proxyErrorKey, he)
			}
		},
	}
	return p
}

// NewProxy returns a new proxy middleware, it can proxy the request to other server.
// It will throw a panic if Target and TargetPicker function is nil.
// It will throw a panic if Rewrites config is not a regexp.
func NewProxy(config ProxyConfig) elton.Handler {
	if config.Target == nil && config.TargetPicker == nil {
		panic(ErrProxyNoTargetFunction)
	}
	rewrites, err := generateRewrites(config.Rewrites)
	if err != nil {
		panic(err)
	}
	skipper := getSkipper(config.Skipper)
	// 默认使用32KB的buffer
	bufPool := newBufferPool(32 * 1024)
	// 静态target的reverse proxy可安全并发复用
	var sharedProxy *httputil.ReverseProxy
	if config.Target != nil {
		sharedProxy = newReverseProxy(config.Target, rewrites, &config, bufPool)
	}
	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		if config.Done != nil {
			defer config.Done(c)
		}
		target := config.Target
		p := sharedProxy
		if target == nil {
			t, done, err := config.TargetPicker(c)
			if err != nil {
				return err
			}
			if done != nil {
				defer done(c)
			}
			// 如果无target，则抛错
			if t == nil {
				return ErrProxyTargetIsNil
			}
			target = t
			p = newReverseProxy(target, rewrites, &config, bufPool)
		}
		c.Set(ProxyTargetKey, target.String())
		if config.Stream {
			sw := &proxyStreamWriter{
				ResponseWriter: c.Response,
				ctx:            c,
			}
			p.ServeHTTP(sw, c.Request)
		} else {
			p.ServeHTTP(c, c.Request)
		}
		if value, exists := c.Get(proxyErrorKey); exists {
			return value.(error)
		}
		return c.Next()
	}
}
