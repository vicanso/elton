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

package middleware

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

func TestCSRF(t *testing.T) {
	assert := assert.New(t)

	t.Run("panic on invalid trusted origin", func(t *testing.T) {
		assert.Panics(func() {
			NewCSRF(CSRFConfig{
				TrustedOrigins: []string{"not-a-url"},
			})
		})
	})

	t.Run("safe methods, same-origin, and cross-site blocking", func(t *testing.T) {
		e := elton.NewWithoutServer()
		e.Use(NewError(ErrorConfig{ResponseType: "json"}))
		e.Use(NewDefaultCSRF())
		e.GET("/form", func(c *elton.Context) error {
			c.BodyBuffer = bytes.NewBufferString("ok")
			return nil
		})
		e.POST("/submit", func(c *elton.Context) error {
			c.BodyBuffer = bytes.NewBufferString("submitted")
			return nil
		})

		// Safe GET with cross-site header succeeds
		reqGet := httptest.NewRequest(http.MethodGet, "https://api.example/form", nil)
		reqGet.Header.Set("Sec-Fetch-Site", "cross-site")
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, reqGet)
		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal("ok", resp.Body.String())

		// Same-origin POST succeeds
		reqSame := httptest.NewRequest(http.MethodPost, "https://api.example/submit", nil)
		reqSame.Header.Set("Sec-Fetch-Site", "same-origin")
		resp = httptest.NewRecorder()
		e.ServeHTTP(resp, reqSame)
		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal("submitted", resp.Body.String())

		// Cross-site POST fails with 403 elton-csrf
		reqCross := httptest.NewRequest(http.MethodPost, "https://api.example/submit", nil)
		reqCross.Header.Set("Sec-Fetch-Site", "cross-site")
		resp = httptest.NewRecorder()
		e.ServeHTTP(resp, reqCross)
		assert.Equal(http.StatusForbidden, resp.Code)
		assert.Contains(resp.Body.String(), ErrCSRFCategory)

		// Mismatched Origin vs Host fails with 403
		reqOrigin := httptest.NewRequest(http.MethodPost, "https://api.example/submit", nil)
		reqOrigin.Host = "api.example"
		reqOrigin.Header.Set("Origin", "https://evil.example")
		resp = httptest.NewRecorder()
		e.ServeHTTP(resp, reqOrigin)
		assert.Equal(http.StatusForbidden, resp.Code)
	})

	t.Run("trusted origins, bypass patterns, custom error handler, and skipper", func(t *testing.T) {
		e := elton.NewWithoutServer()
		customErr := errors.New("csrf blocked")
		var gotErr error
		e.Use(NewCSRF(CSRFConfig{
			TrustedOrigins: []string{"https://app.example"},
			BypassPatterns: []string{"/webhooks/"},
			ErrorHandler: func(_ *elton.Context, err error) error {
				gotErr = err
				return hes.New(customErr.Error(), hes.WithStatus(http.StatusForbidden), hes.WithCategory(ErrCSRFCategory))
			},
		}))
		e.POST("/api", func(c *elton.Context) error {
			c.BodyBuffer = bytes.NewBufferString("api-ok")
			return nil
		})
		e.POST("/webhooks/stripe", func(c *elton.Context) error {
			c.BodyBuffer = bytes.NewBufferString("webhook-ok")
			return nil
		})

		// Trusted origin succeeds even with cross-site header
		reqTrusted := httptest.NewRequest(http.MethodPost, "https://api.example/api", nil)
		reqTrusted.Host = "api.example"
		reqTrusted.Header.Set("Origin", "https://app.example")
		reqTrusted.Header.Set("Sec-Fetch-Site", "cross-site")
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, reqTrusted)
		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal("api-ok", resp.Body.String())

		// Bypass pattern succeeds for cross-site webhook POST
		reqHook := httptest.NewRequest(http.MethodPost, "https://api.example/webhooks/stripe", nil)
		reqHook.Header.Set("Sec-Fetch-Site", "cross-site")
		resp = httptest.NewRecorder()
		e.ServeHTTP(resp, reqHook)
		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal("webhook-ok", resp.Body.String())

		// Untrusted origin invokes custom ErrorHandler
		reqUntrusted := httptest.NewRequest(http.MethodPost, "https://api.example/api", nil)
		reqUntrusted.Host = "api.example"
		reqUntrusted.Header.Set("Origin", "https://evil.example")
		resp = httptest.NewRecorder()
		e.ServeHTTP(resp, reqUntrusted)
		assert.Equal(http.StatusForbidden, resp.Code)
		assert.NotNil(gotErr)

		// Skipper bypasses CSRF check
		skipFN := NewCSRF(CSRFConfig{
			Skipper: func(*elton.Context) bool { return true },
		})
		c := elton.NewContext(httptest.NewRecorder(), reqUntrusted)
		called := false
		c.Next = func() error {
			called = true
			return nil
		}
		assert.Nil(skipFN(c))
		assert.True(called)
	})
}
