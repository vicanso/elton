// MIT License

// Copyright (c) 2026 Tree Xie

package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
)

func TestSecurityHeaders(t *testing.T) {
	assert := assert.New(t)

	t.Run("defaults", func(t *testing.T) {
		fn := NewDefaultSecurityHeaders()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		c := elton.NewContext(httptest.NewRecorder(), req)
		called := false
		c.Next = func() error {
			called = true
			return nil
		}
		err := fn(c)
		assert.Nil(err)
		assert.True(called)
		assert.Equal("nosniff", c.GetHeader("X-Content-Type-Options"))
		assert.Equal("DENY", c.GetHeader("X-Frame-Options"))
		assert.Equal("strict-origin-when-cross-origin", c.GetHeader("Referrer-Policy"))
	})

	t.Run("full options and omissions", func(t *testing.T) {
		fn := NewSecurityHeaders(SecurityHeadersConfig{
			DisableContentTypeNosniff: true,
			XFrameOptions:             "-",
			ReferrerPolicy:            "-",
			XSSProtection:             "0",
			HSTSMaxAge:                365 * 24 * time.Hour,
			HSTSIncludeSubDomains:     true,
			HSTSPreload:               true,
			ContentSecurityPolicy:     "default-src 'self'",
			PermissionsPolicy:         "geolocation=()",
			CrossOriginOpenerPolicy:   "same-origin",
			CrossOriginResourcePolicy: "same-site",
			CustomHeaders: map[string]string{
				"X-Custom-Security": "enabled",
			},
		})
		c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		c.Next = func() error { return nil }
		assert.Nil(fn(c))
		assert.Empty(c.GetHeader("X-Content-Type-Options"))
		assert.Empty(c.GetHeader("X-Frame-Options"))
		assert.Empty(c.GetHeader("Referrer-Policy"))
		assert.Equal("0", c.GetHeader("X-XSS-Protection"))
		assert.Equal("max-age=31536000; includeSubDomains; preload", c.GetHeader("Strict-Transport-Security"))
		assert.Equal("default-src 'self'", c.GetHeader("Content-Security-Policy"))
		assert.Equal("geolocation=()", c.GetHeader("Permissions-Policy"))
		assert.Equal("same-origin", c.GetHeader("Cross-Origin-Opener-Policy"))
		assert.Equal("same-site", c.GetHeader("Cross-Origin-Resource-Policy"))
		assert.Equal("enabled", c.GetHeader("X-Custom-Security"))
	})

	t.Run("skipper", func(t *testing.T) {
		fn := NewSecurityHeaders(SecurityHeadersConfig{
			Skipper: func(_ *elton.Context) bool { return true },
		})
		c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		c.Next = func() error { return nil }
		assert.Nil(fn(c))
		assert.Empty(c.GetHeader("X-Content-Type-Options"))
	})
}
