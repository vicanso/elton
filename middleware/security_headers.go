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
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/vicanso/elton/v2"
)

// SecurityHeadersConfig configures standard HTTP security response headers.
// For string fields with defaults (XFrameOptions, ReferrerPolicy), set "-" to omit the header.
type SecurityHeadersConfig struct {
	Skipper elton.Skipper
	// DisableContentTypeNosniff disables "X-Content-Type-Options: nosniff" when true.
	DisableContentTypeNosniff bool
	// XFrameOptions sets X-Frame-Options; defaults to "DENY". Use "-" to omit.
	XFrameOptions string
	// ReferrerPolicy sets Referrer-Policy; defaults to "strict-origin-when-cross-origin". Use "-" to omit.
	ReferrerPolicy string
	// XSSProtection sets X-XSS-Protection if non-empty (e.g., "0").
	XSSProtection string
	// HSTSMaxAge enables Strict-Transport-Security when > 0.
	HSTSMaxAge            time.Duration
	HSTSIncludeSubDomains bool
	HSTSPreload           bool
	// ContentSecurityPolicy sets Content-Security-Policy when non-empty.
	ContentSecurityPolicy string
	// PermissionsPolicy sets Permissions-Policy when non-empty.
	PermissionsPolicy string
	// CrossOriginOpenerPolicy sets Cross-Origin-Opener-Policy when non-empty.
	CrossOriginOpenerPolicy string
	// CrossOriginResourcePolicy sets Cross-Origin-Resource-Policy when non-empty.
	CrossOriginResourcePolicy string
	// CustomHeaders sets any additional custom headers.
	CustomHeaders map[string]string
}

type precomputedSecurityHeader struct {
	canonKey string
	vals     []string
}

// NewDefaultSecurityHeaders returns security headers middleware with safe defaults
// (X-Content-Type-Options: nosniff, X-Frame-Options: DENY, Referrer-Policy: strict-origin-when-cross-origin).
func NewDefaultSecurityHeaders() elton.Handler {
	return NewSecurityHeaders(SecurityHeadersConfig{})
}

// NewSecurityHeaders returns a middleware applying precomputed security headers to every response.
func NewSecurityHeaders(config SecurityHeadersConfig) elton.Handler {
	skipper := getSkipper(config.Skipper)
	var pairs []precomputedSecurityHeader
	add := func(k, v string) {
		pairs = append(pairs, precomputedSecurityHeader{
			canonKey: textproto.CanonicalMIMEHeaderKey(k),
			vals:     []string{v},
		})
	}

	if !config.DisableContentTypeNosniff {
		add("X-Content-Type-Options", "nosniff")
	}

	xfo := config.XFrameOptions
	if xfo == "" {
		xfo = "DENY"
	}
	if xfo != "-" {
		add("X-Frame-Options", xfo)
	}

	rp := config.ReferrerPolicy
	if rp == "" {
		rp = "strict-origin-when-cross-origin"
	}
	if rp != "-" {
		add("Referrer-Policy", rp)
	}

	if config.XSSProtection != "" {
		add("X-XSS-Protection", config.XSSProtection)
	}

	if config.HSTSMaxAge > 0 {
		var sb strings.Builder
		sb.WriteString("max-age=")
		sb.WriteString(strconv.FormatInt(int64(config.HSTSMaxAge.Seconds()), 10))
		if config.HSTSIncludeSubDomains {
			sb.WriteString("; includeSubDomains")
		}
		if config.HSTSPreload {
			sb.WriteString("; preload")
		}
		add("Strict-Transport-Security", sb.String())
	}

	if config.ContentSecurityPolicy != "" {
		add("Content-Security-Policy", config.ContentSecurityPolicy)
	}
	if config.PermissionsPolicy != "" {
		add("Permissions-Policy", config.PermissionsPolicy)
	}
	if config.CrossOriginOpenerPolicy != "" {
		add("Cross-Origin-Opener-Policy", config.CrossOriginOpenerPolicy)
	}
	if config.CrossOriginResourcePolicy != "" {
		add("Cross-Origin-Resource-Policy", config.CrossOriginResourcePolicy)
	}
	for k, v := range config.CustomHeaders {
		if k != "" && v != "" {
			add(k, v)
		}
	}

	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		hdr := c.Header()
		for _, p := range pairs {
			hdr[p.canonKey] = p.vals
		}
		return c.Next()
	}
}
