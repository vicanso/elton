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
	"crypto/sha1"
	"encoding/base64"
	jsonv2 "encoding/json/v2"
	"io"
	"strconv"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

// getSkipper returns the skipper if it's not nil,
// otherwise returns elton.DefaultSkipper
func getSkipper(skipper elton.Skipper) elton.Skipper {
	if skipper == nil {
		return elton.DefaultSkipper
	}
	return skipper
}

// wrapAsHesError returns the *hes.Error of err if err's chain contains one,
// otherwise wraps err as an internal server error exception with the category
// (hes.Wrap sets StatusCode 500 and Exception=true for non-hes errors).
func wrapAsHesError(err error, category string) *hes.Error {
	if he, ok := hes.As(err); ok {
		return he
	}
	return hes.Wrap(err, hes.WithCategory(category))
}

// genETag generates an etag of the buffer by sha1
func genETag(buf []byte) string {
	size := len(buf)
	if size == 0 {
		return `"0-2jmj7l5rSw0yVb_vlWAYkK_YBwk="`
	}
	sum := sha1.Sum(buf)
	var out [64]byte
	out[0] = '"'
	n := len(strconv.AppendInt(out[:1], int64(size), 16))
	out[n] = '-'
	n++
	base64.URLEncoding.Encode(out[n:], sum[:])
	n += base64.URLEncoding.EncodedLen(len(sum))
	out[n] = '"'
	n++
	return string(out[:n])
}

// encodeJSON streams v as compact JSON into buf using Go 1.27 encoding/json/v2.
func encodeJSON(buf *bytes.Buffer, v any, opts ...jsonv2.Options) error {
	return jsonv2.MarshalWrite(buf, v, opts...)
}

// pipeBodyToWriter streams c.Body (io.Reader or io.WriterTo) to w and closes it if it implements io.Closer.
func pipeBodyToWriter(c *elton.Context, w io.Writer) error {
	if closer, ok := c.Body.(io.Closer); ok {
		defer func() {
			_ = closer.Close()
		}()
	}
	if r, ok := c.Body.(io.Reader); ok {
		_, err := io.Copy(w, r)
		return err
	}
	if wt, ok := c.Body.(io.WriterTo); ok {
		_, err := wt.WriteTo(w)
		return err
	}
	return nil
}
