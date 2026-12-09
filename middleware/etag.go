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
	"net/textproto"

	"github.com/vicanso/elton/v2"
)

var canonHeaderETag = textproto.CanonicalMIMEHeaderKey(elton.HeaderETag)

type (
	// ETagConfig ETag config
	ETagConfig struct {
		Skipper elton.Skipper
	}
)

// NewDefaultETag returns a default ETag middleware, it will use sha1 to generate etag.
func NewDefaultETag() elton.Handler {
	return NewETag(ETagConfig{})
}

// NewETag returns a default ETag middleware.
func NewETag(config ETagConfig) elton.Handler {
	skipper := getSkipper(config.Skipper)
	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		err := c.Next()
		if err != nil {
			return err
		}
		bodyBuf := c.BodyBuffer
		// 如果无内容或已设置 ETag ，则跳过
		// 因为没有内容生不生成ETag意义不大
		respHdr := c.Header()
		hasETag := len(respHdr[canonHeaderETag]) > 0 && respHdr[canonHeaderETag][0] != ""
		if bodyBuf == nil || bodyBuf.Len() == 0 || hasETag {
			return nil
		}
		// 如果响应状态码不为0 而且( < 200 或者 >= 300)，则跳过
		// 如果未设置状态码，最终为200
		statusCode := c.StatusCode
		if statusCode != 0 &&
			(statusCode < http.StatusOK ||
				statusCode >= http.StatusMultipleChoices) {
			return nil
		}
		if eTag := genETag(bodyBuf.Bytes()); eTag != "" {
			respHdr[canonHeaderETag] = []string{eTag}
		}
		return nil
	}
}
