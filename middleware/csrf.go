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
	"net/http"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

const (
	// ErrCSRFCategory csrf error category
	ErrCSRFCategory = "elton-csrf"
)

// CSRFConfig configures Cross-Origin Request Forgery protection using Go stdlib http.CrossOriginProtection
// (Sec-Fetch-Site and Origin/Host checks on unsafe HTTP methods without cookies or tokens).
type CSRFConfig struct {
	// Skipper skipper function
	Skipper elton.Skipper
	// TrustedOrigins exact origins permitted to send cross-origin unsafe requests (e.g. "https://app.example.com")
	TrustedOrigins []string
	// BypassPatterns net/http ServeMux patterns exempted from CSRF checks (e.g. "/webhooks/")
	BypassPatterns []string
	// ErrorHandler optional hook invoked when a request is rejected; defaults to 403 Forbidden *hes.Error
	ErrorHandler func(c *elton.Context, err error) error
}

// NewDefaultCSRF returns CSRF protection middleware with default stdlib rules.
func NewDefaultCSRF() elton.Handler {
	return NewCSRF(CSRFConfig{})
}

// NewCSRF returns CSRF protection middleware backed by http.CrossOriginProtection.
// Panics at construction time if any TrustedOrigins or BypassPatterns entry is invalid.
func NewCSRF(config CSRFConfig) elton.Handler {
	skipper := getSkipper(config.Skipper)
	protection := http.NewCrossOriginProtection()
	for _, origin := range config.TrustedOrigins {
		if err := protection.AddTrustedOrigin(origin); err != nil {
			panic(err)
		}
	}
	for _, pattern := range config.BypassPatterns {
		protection.AddInsecureBypassPattern(pattern)
	}
	errHandler := config.ErrorHandler
	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		if err := protection.Check(c.Request); err != nil {
			if errHandler != nil {
				return errHandler(c, err)
			}
			return hes.New(err.Error(),
				hes.WithStatus(http.StatusForbidden),
				hes.WithCategory(ErrCSRFCategory))
		}
		return c.Next()
	}
}
