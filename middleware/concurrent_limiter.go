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
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

var (
	// ErrSubmitTooFrequently submit too frequently
	ErrSubmitTooFrequently = &hes.Error{
		StatusCode: http.StatusBadRequest,
		Message:    "submit too frequently",
		Category:   ErrConcurrentLimiterCategory,
	}
	// ErrTooManyRequests too many request
	ErrTooManyRequests = &hes.Error{
		StatusCode: http.StatusTooManyRequests,
		Message:    "too many requests",
		Category:   ErrConcurrentLimiterCategory,
	}
	// ErrNotAllowEmpty not allow empty
	ErrNotAllowEmpty = &hes.Error{
		StatusCode: http.StatusBadRequest,
		Message:    "empty value is not allowed",
		Category:   ErrConcurrentLimiterCategory,
	}
	ErrRequireLockFunction = errors.New("require lock function")
)

const (
	ipKey     = ":ip"
	headerKey = "h:"
	queryKey  = "q:"
	paramKey  = "p:"
	// ErrConcurrentLimiterCategory concurrent limiter error category
	ErrConcurrentLimiterCategory = "elton-concurrent-limiter"
)

type KeyGenerator func(*elton.Context) (string, error)

// ConcurrentLimiterBodyValue extracts a value from the request body by name
// (typically a JSON path or field). Used when Keys contains a plain name
// that is neither :ip / h: / q: / p: prefixes.
// If ConcurrentLimiterConfig.BodyValue is nil, body keys are ignored (empty value).
type ConcurrentLimiterBodyValue func(c *elton.Context, name string) string

type (
	// ConcurrentLimiterLock lock the key
	ConcurrentLimiterLock func(string, *elton.Context) (bool, func(), error)
	// Config concurrent limiter config
	ConcurrentLimiterConfig struct {
		// KeyGenerator generate custom key
		KeyGenerator KeyGenerator
		// Keys 用于生成锁ID的字段列表，各字段值以英文逗号拼接，语法如下：
		//   - ":ip"    : 客户端真实IP
		//   - "h:name" : 请求头name的值
		//   - "q:name" : query参数name的值
		//   - "p:name" : 路由参数name的值
		//   - 其它     : 通过 BodyValue 从请求体取值；未配置 BodyValue 时不处理（空字符串）
		Keys []string
		// BodyValue 从请求体按 name 取值。未设置时，Keys 中的 body 字段不解析。
		BodyValue ConcurrentLimiterBodyValue
		// Lock lock function
		Lock    ConcurrentLimiterLock
		Skipper elton.Skipper
		// NotAllowEmpty if value is empty, will return error
		NotAllowEmpty bool
	}
	// concurrentLimiterKeyInfo the concurrent key's info
	concurrentLimiterKeyInfo struct {
		Name   string
		Params bool
		Query  bool
		Header bool
		Body   bool
		IP     bool
	}
	// GlobalConcurrentLimiterConfig global concurrent limiter config
	GlobalConcurrentLimiterConfig struct {
		Skipper elton.Skipper
		// Max maximum allowed concurrent in-flight requests; must be > 0
		Max uint32
	}
)

// NewConcurrentLimiter returns a new concurrent limiter middleware.
// It will throw a panic if Lock function is nil.
func NewConcurrentLimiter(config ConcurrentLimiterConfig) elton.Handler {

	if config.Lock == nil {
		panic(ErrRequireLockFunction)
	}
	keys := make([]*concurrentLimiterKeyInfo, 0)
	// 根据配置生成key的处理
	for _, key := range config.Keys {
		if key == ipKey {
			keys = append(keys, &concurrentLimiterKeyInfo{
				IP: true,
			})
			continue
		}
		if name, ok := strings.CutPrefix(key, headerKey); ok {
			keys = append(keys, &concurrentLimiterKeyInfo{
				Name:   name,
				Header: true,
			})
			continue
		}
		if name, ok := strings.CutPrefix(key, queryKey); ok {
			keys = append(keys, &concurrentLimiterKeyInfo{
				Name:  name,
				Query: true,
			})
			continue
		}
		if name, ok := strings.CutPrefix(key, paramKey); ok {
			keys = append(keys, &concurrentLimiterKeyInfo{
				Name:   name,
				Params: true,
			})
			continue
		}
		keys = append(keys, &concurrentLimiterKeyInfo{
			Name: key,
			Body: true,
		})
	}
	skipper := getSkipper(config.Skipper)
	bodyValue := config.BodyValue
	keyLength := len(keys)
	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		var sb strings.Builder
		// 先申请假定每个value的长度
		sb.Grow(8 * keyLength)
		// 获取 lock 的key
		for i, key := range keys {
			v := ""
			name := key.Name
			if key.IP {
				v = c.RealIP()
			} else if key.Header {
				v = c.GetRequestHeader(name)
			} else if key.Query {
				v = c.QueryParam(name)
			} else if key.Params {
				v = c.Param(name)
			} else if bodyValue != nil {
				v = bodyValue(c, name)
			}
			if config.NotAllowEmpty && len(v) == 0 {
				return ErrNotAllowEmpty
			}
			sb.WriteString(v)
			if i < keyLength-1 {
				sb.WriteByte(',')
			}
		}
		// 如果有指定key的生成函数
		if config.KeyGenerator != nil {
			customKey, err := config.KeyGenerator(c)
			if err != nil {
				return err
			}
			if sb.Len() != 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(customKey)
		}
		lockKey := sb.String()

		success, unlock, err := config.Lock(lockKey, c)
		if err != nil {
			return hes.Wrap(err)
		}
		if !success {
			return ErrSubmitTooFrequently
		}

		if unlock != nil {
			defer unlock()
		}

		return c.Next()
	}
}

// NewGlobalConcurrentLimiter returns a new global concurrent limiter,
// it panics if Max == 0 and allows up to Max concurrent in-flight requests.
func NewGlobalConcurrentLimiter(config GlobalConcurrentLimiterConfig) elton.Handler {
	if config.Max == 0 {
		panic(errors.New("global concurrent limiter max must be greater than 0"))
	}
	count := atomic.Uint32{}
	skipper := getSkipper(config.Skipper)
	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		value := count.Add(1)
		// add ^uint32(0) means decrease 1
		defer count.Add(^uint32(0))
		if value > config.Max {
			return ErrTooManyRequests
		}
		return c.Next()
	}
}
