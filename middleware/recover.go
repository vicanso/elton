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
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

const (
	// ErrRecoverCategory recover error category
	ErrRecoverCategory = "elton-recover"
	// RecoverStackKey context key storing captured panic stack trace ([]byte)
	RecoverStackKey = "_recoverStack"
)

type (
	// OnPanic panic callback invoked before writing the 500 error response
	OnPanic func(c *elton.Context, err error, stack []byte)
	// RecoverConfig recover middleware config
	RecoverConfig struct {
		Skipper      elton.Skipper
		OnPanic      OnPanic
		DisableStack bool
	}
)

// NewRecover returns a recover middleware with default settings.
func NewRecover() elton.Handler {
	return NewRecoverWithConfig(RecoverConfig{})
}

// NewRecoverWithConfig returns a recover middleware that recovers from panics,
// records StatusCode 500 and written bytes, captures stack traces for hooks (never sent to clients),
// and emits an `elton-recover` error.
func NewRecoverWithConfig(config RecoverConfig) elton.Handler {
	skipper := config.Skipper
	return func(c *elton.Context) error {
		if skipper != nil && skipper(c) {
			return c.Next()
		}
		defer func() {
			if r := recover(); r != nil {
				err, ok := r.(error)
				if !ok {
					err = fmt.Errorf("%v", r)
				}

				he := hes.Wrap(err,
					hes.WithCategory(ErrRecoverCategory),
					hes.WithStatus(http.StatusInternalServerError))
				var stack []byte
				if !config.DisableStack {
					stack = debug.Stack()
				}
				c.Set(RecoverStackKey, stack)
				if config.OnPanic != nil {
					config.OnPanic(c, he, stack)
				}
				if e := c.Elton(); e != nil {
					e.EmitError(c, he)
				}
				if c.Committed {
					return
				}
				c.StatusCode = he.StatusCode
				// 出错时清除部分响应头
				h := c.Header()
				h.Del(elton.HeaderETag)
				h.Del(elton.HeaderLastModified)
				h.Del(elton.HeaderContentEncoding)
				h.Del(elton.HeaderContentLength)
				// 直接对Response写入数据，则将 Committed设置为 true
				c.Committed = true
				resp := c.Response
				buf := []byte(he.Error())
				if strings.Contains(c.GetRequestHeader("Accept"), "application/json") {
					// 序列化失败时保持 text 输出
					if b, e := he.ToJSON(); e == nil {
						c.SetHeader(elton.HeaderContentType, elton.MIMEApplicationJSON)
						buf = b
					}
				}
				resp.WriteHeader(he.StatusCode)
				n, writeErr := resp.Write(buf)
				c.AddWrittenBytes(int64(n))
				if writeErr != nil {
					if e := c.Elton(); e != nil {
						e.EmitError(c, writeErr)
					}
				}
			}
		}()
		return c.Next()
	}
}
