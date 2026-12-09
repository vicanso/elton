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
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
)

func TestRecoverResponseText(t *testing.T) {
	// panic响应返回text
	assert := assert.New(t)
	var ctx *elton.Context
	e := elton.New()
	e.Use(NewRecover())
	e.GET("/", func(c *elton.Context) error {
		ctx = c
		panic("abc")
	})
	req := httptest.NewRequest("GET", "https://aslant.site/", nil)
	resp := httptest.NewRecorder()
	keys := []string{
		elton.HeaderETag,
		elton.HeaderLastModified,
		elton.HeaderContentEncoding,
		elton.HeaderContentLength,
	}
	for _, key := range keys {
		resp.Header().Set(key, "a")
	}

	catchError := false
	e.OnError(func(_ *elton.Context, _ error) {
		catchError = true
	})

	e.ServeHTTP(resp, req)
	assert.Equal(http.StatusInternalServerError, resp.Code)
	assert.Equal("statusCode=500, category=elton-recover, message=abc, exception=true", resp.Body.String())
	assert.Equal(http.StatusInternalServerError, ctx.StatusCode)
	assert.Equal(int64(len(resp.Body.Bytes())), ctx.WrittenBytes())
	assert.True(ctx.Committed)
	assert.True(catchError)
	stackVal := elton.GetContextValue[[]byte](ctx, RecoverStackKey)
	assert.NotEmpty(stackVal)
	for _, key := range keys {
		assert.Empty(ctx.GetHeader(key), "header should be resetted")
	}
}
func TestRecoverResponseJSON(t *testing.T) {
	// 响应返回json
	assert := assert.New(t)
	e := elton.New()
	e.Use(NewRecover())
	e.GET("/", func(c *elton.Context) error {
		panic("abc")
	})
	req := httptest.NewRequest("GET", "https://aslant.site/", nil)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	resp := httptest.NewRecorder()
	e.ServeHTTP(resp, req)
	assert.Equal(500, resp.Code)
	assert.Equal(elton.MIMEApplicationJSON, resp.Header().Get(elton.HeaderContentType))
	assert.NotEmpty(resp.Body.Bytes())
}

func TestRecoverWithConfigAndOuterLogger(t *testing.T) {
	assert := assert.New(t)

	t.Run("OnPanic receives stack without leaking to client; Logger/Stats see 500", func(t *testing.T) {
		e := elton.NewWithoutServer()
		var loggedStatus string
		var loggedBytes int
		e.Use(NewStats(StatsConfig{
			OnStats: func(info *StatsInfo, _ *elton.Context) {
				assert.Equal(http.StatusInternalServerError, info.Status)
				loggedBytes = info.Size
			},
		}))
		e.Use(NewLogger(LoggerConfig{
			Format: "{status} {size}",
			OnLog: func(str string, _ *elton.Context) {
				loggedStatus = str
			},
		}))
		var hookErr error
		var hookStack []byte
		e.Use(NewRecoverWithConfig(RecoverConfig{
			OnPanic: func(_ *elton.Context, err error, stack []byte) {
				hookErr = err
				hookStack = stack
			},
		}))
		e.GET("/boom", func(_ *elton.Context) error {
			panic("secret panic details")
		})

		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/boom", nil))
		assert.Equal(http.StatusInternalServerError, resp.Code)
		assert.NotNil(hookErr)
		assert.Contains(string(hookStack), "goroutine")
		assert.NotContains(resp.Body.String(), "goroutine")
		assert.Equal("500 "+strconv.Itoa(len(resp.Body.Bytes())), loggedStatus)
		assert.Greater(loggedBytes, 0)
	})

	t.Run("DisableStack, Skipper, already committed, and nil Elton", func(t *testing.T) {
		fn := NewRecoverWithConfig(RecoverConfig{
			DisableStack: true,
		})
		c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		c.Next = func() error {
			panic("no-elton")
		}
		assert.Nil(fn(c))
		assert.Equal(http.StatusInternalServerError, c.StatusCode)
		assert.Nil(elton.GetContextValue[[]byte](c, RecoverStackKey))

		// Already committed panic does not overwrite headers/body
		cCommitted := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		cCommitted.StatusCode = http.StatusOK
		cCommitted.Next = func() error {
			cCommitted.Committed = true
			panic("after-commit")
		}
		assert.Nil(fn(cCommitted))
		assert.Equal(http.StatusOK, cCommitted.StatusCode)

		// Skipper skips recovery wrapper
		fnSkip := NewRecoverWithConfig(RecoverConfig{
			Skipper: func(*elton.Context) bool { return true },
		})
		cSkip := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		cSkip.Next = func() error { return nil }
		assert.Nil(fnSkip(cSkip))
	})
}
