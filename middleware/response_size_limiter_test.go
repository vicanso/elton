// MIT License

// Copyright (c) 2021 Tree Xie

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
)

func TestResponseSizeLimiter(t *testing.T) {
	assert := assert.New(t)

	fn := NewResponseSizeLimiter(ResponseSizeLimiterConfig{
		MaxSize: 5,
	})

	c := elton.NewContext(nil, nil)
	c.BodyBuffer = bytes.NewBufferString("test")
	c.Next = func() error {
		return nil
	}
	err := fn(c)
	assert.Nil(err)

	c.BodyBuffer = bytes.NewBufferString("Hello World!")
	err = fn(c)
	assert.Equal(ErrResponseTooLarge, err)

	// Panic on MaxSize <= 0
	assert.Panics(func() {
		NewResponseSizeLimiter(ResponseSizeLimiterConfig{MaxSize: 0})
	})

	// Skipper + downstream error propagation
	skipFn := NewResponseSizeLimiter(ResponseSizeLimiterConfig{
		MaxSize: 1,
		Skipper: func(_ *elton.Context) bool { return true },
	})
	cSkip := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	cSkip.BodyBuffer = bytes.NewBufferString("long")
	cSkip.Next = func() error { return nil }
	assert.Nil(skipFn(cSkip))

	downErr := errors.New("downstream err")
	cErr := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	cErr.Next = func() error { return downErr }
	assert.Equal(downErr, fn(cErr))
}
