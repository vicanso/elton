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
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/textproto"
	"regexp"
	"strings"

	"github.com/vicanso/elton/v2"
)

var (
	canonCompContentEncoding = textproto.CanonicalMIMEHeaderKey(elton.HeaderContentEncoding)
	canonCompContentType     = textproto.CanonicalMIMEHeaderKey(elton.HeaderContentType)
	canonCompAcceptEncoding  = textproto.CanonicalMIMEHeaderKey(elton.HeaderAcceptEncoding)
	canonCompContentLength   = textproto.CanonicalMIMEHeaderKey(elton.HeaderContentLength)
	canonCompVary            = textproto.CanonicalMIMEHeaderKey("Vary")
	canonCompETag            = textproto.CanonicalMIMEHeaderKey(elton.HeaderETag)
)

var (
	// DefaultCompressRegexp compress text, javascript, json and wasm
	DefaultCompressRegexp = regexp.MustCompile("text|javascript|json|wasm|font")
)

const (
	// DefaultCompressMinLength min compress length(1KB)
	DefaultCompressMinLength = 1024
)

const IgnoreCompression = -128

type (
	// Compressor compressor interface
	Compressor interface {
		// Accept accept check function
		Accept(c *elton.Context, bodySize int) (acceptable bool, encoding string)
		// Compress compress function
		Compress([]byte, ...int) (*bytes.Buffer, error)
		// Pipe pipe function
		Pipe(*elton.Context) error
	}
	// Config compress config
	CompressConfig struct {
		// Checker check the data is compressable
		Checker *regexp.Regexp
		// Compressors compressor list
		Compressors []Compressor
		// Skipper skipper function
		Skipper elton.Skipper
		// DynamicLevel return dynamic level
		DynamicLevel func(c *elton.Context, bodySize int, encoding string) int
		// OnBeforeCompress before compress event
		OnBeforeCompress func(c *elton.Context) error
	}
)

// parseQualityValue parses an RFC 9110 qvalue (0..1 with up to 3 decimals) without allocations.
func parseQualityValue(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if len(s) == 0 {
		return 0, false
	}
	if s[0] == '1' {
		if len(s) == 1 {
			return 1, true
		}
		if s[1] != '.' || len(s) > 5 {
			return 0, false
		}
		for i := 2; i < len(s); i++ {
			if s[i] != '0' {
				return 0, false
			}
		}
		return 1, true
	}
	if s[0] == '0' {
		if len(s) == 1 {
			return 0, true
		}
		if s[1] != '.' || len(s) > 5 {
			return 0, false
		}
		val := 0.0
		scale := 0.1
		for i := 2; i < len(s); i++ {
			ch := s[i]
			if ch < '0' || ch > '9' {
				return 0, false
			}
			val += float64(ch-'0') * scale
			scale *= 0.1
		}
		return val, true
	}
	return 0, false
}

// parseAcceptEncodingQuality resolves the client quality weight for encoding in Accept-Encoding.
// Returns (q, matched). Explicit matches take precedence over "*" wildcard; q == 0 rejects.
func parseAcceptEncodingQuality(header, encoding string) (float64, bool) {
	if header == "" || encoding == "" {
		return 0, false
	}
	explicitFound := false
	explicitQ := 0.0
	wildcardFound := false
	wildcardQ := 0.0

	rest := header
	for rest != "" {
		var item string
		if comma := strings.IndexByte(rest, ','); comma >= 0 {
			item, rest = rest[:comma], rest[comma+1:]
		} else {
			item, rest = rest, ""
		}
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		coding, params, hasSemi := strings.Cut(item, ";")
		coding = strings.TrimSpace(coding)
		if coding == "" {
			continue
		}

		isExplicit := strings.EqualFold(coding, encoding)
		isWildcard := !isExplicit && coding == "*"
		if !isExplicit && !isWildcard {
			continue
		}

		q := 1.0
		if hasSemi {
			paramRest := params
			for paramRest != "" {
				var param string
				if semi := strings.IndexByte(paramRest, ';'); semi >= 0 {
					param, paramRest = paramRest[:semi], paramRest[semi+1:]
				} else {
					param, paramRest = paramRest, ""
				}
				k, v, ok := strings.Cut(param, "=")
				if !ok {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(k), "q") {
					parsed, valid := parseQualityValue(v)
					if valid {
						q = parsed
					} else {
						q = 0
					}
					break
				}
			}
		}

		if isExplicit {
			explicitFound = true
			explicitQ = q
		} else if !wildcardFound || q > wildcardQ {
			wildcardFound = true
			wildcardQ = q
		}
	}

	if explicitFound {
		return explicitQ, explicitQ > 0
	}
	if wildcardFound {
		return wildcardQ, wildcardQ > 0
	}
	return 0, false
}

// isDefaultCompressibleContentType matches the default compressible MIME substrings without regexp.
func isDefaultCompressibleContentType(ct string) bool {
	return strings.Contains(ct, "text") ||
		strings.Contains(ct, "javascript") ||
		strings.Contains(ct, "json") ||
		strings.Contains(ct, "wasm") ||
		strings.Contains(ct, "font")
}

// AcceptEncoding check request accept encoding (respecting RFC 9110 q-values and q=0 rejection).
func AcceptEncoding(c *elton.Context, encoding string) (bool, string) {
	var acceptEncoding string
	if c.Request.Header != nil {
		if vals := c.Request.Header[canonCompAcceptEncoding]; len(vals) > 0 {
			acceptEncoding = vals[0]
		}
	}
	if q, ok := parseAcceptEncodingQuality(acceptEncoding, encoding); ok && q > 0 {
		return true, encoding
	}
	return false, ""
}

// AddCompressor to the compress config
func (conf *CompressConfig) AddCompressor(compressor Compressor) {
	if conf.Compressors == nil {
		conf.Compressors = make([]Compressor, 0)
	}
	conf.Compressors = append(conf.Compressors, compressor)
}

// NewCompressConfig returns a compress config with multi-compressor
func NewCompressConfig(compressors ...Compressor) CompressConfig {
	cfg := CompressConfig{}
	for _, compressor := range compressors {
		cfg.AddCompressor(compressor)
	}
	return cfg
}

// countingResponseWriter records bytes written through a streaming Pipe into Context.WrittenBytes.
type countingResponseWriter struct {
	http.ResponseWriter
	ctx *elton.Context
}

func (w *countingResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.ctx.AddWrittenBytes(int64(n))
	return n, err
}

// NewDefaultCompress return a new compress middleware, it include gzip compress
func NewDefaultCompress() elton.Handler {
	cfg := NewCompressConfig(NewGzipCompressor())
	return NewCompress(cfg)
}

// NewCompress return a new compress middleware.
// It will use 'text|javascript|json|wasm|font' as default content type checker for compress.
// It will throw a panic if the compressors is empty.
func NewCompress(config CompressConfig) elton.Handler {
	skipper := getSkipper(config.Skipper)
	customChecker := config.Checker
	compressorList := config.Compressors
	if len(compressorList) == 0 {
		panic(errors.New("compressor can't be empty"))
	}
	dynamicLevel := config.DynamicLevel
	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		err := c.Next()
		if err != nil {
			return err
		}
		isReaderBody := c.IsReaderBody()
		_, isWriterToBody := c.Body.(io.WriterTo)
		isStreamBody := isReaderBody || isWriterToBody
		// 如果数据为空，而且body不是流式body，直接跳过
		if c.BodyBuffer == nil && !isStreamBody {
			return nil
		}

		respHdr := c.Header()
		// encoding 不为空，已做处理，无需要压缩
		if vals := respHdr[canonCompContentEncoding]; len(vals) > 0 && vals[0] != "" {
			return nil
		}
		var contentType string
		if vals := respHdr[canonCompContentType]; len(vals) > 0 {
			contentType = vals[0]
		}
		// 数据类型为非可压缩，则返回
		if customChecker != nil {
			if !customChecker.MatchString(contentType) {
				return nil
			}
		} else if !isDefaultCompressibleContentType(contentType) {
			return nil
		}
		if config.OnBeforeCompress != nil {
			err = config.OnBeforeCompress(c)
			if err != nil {
				return err
			}
		}

		var body []byte
		if c.BodyBuffer != nil {
			body = c.BodyBuffer.Bytes()
		}
		// 对于reader/writerTo流式body，无法预先判断长度，认为长度为-1
		bodySize := -1
		if !isStreamBody {
			// 如果数据长度少于最小压缩长度
			bodySize = len(body)
		}

		var chosen Compressor
		var chosenEncoding string
		if len(compressorList) == 1 {
			if acceptable, encoding := compressorList[0].Accept(c, bodySize); acceptable {
				chosen = compressorList[0]
				chosenEncoding = encoding
			}
		} else {
			var acceptHeader string
			if c.Request.Header != nil {
				if vals := c.Request.Header[canonCompAcceptEncoding]; len(vals) > 0 {
					acceptHeader = vals[0]
				}
			}
			bestQ := -1.0
			for _, compressor := range compressorList {
				acceptable, encoding := compressor.Accept(c, bodySize)
				if !acceptable {
					continue
				}
				q, ok := parseAcceptEncodingQuality(acceptHeader, encoding)
				if !ok {
					// Custom Compressor implementation without standard Accept-Encoding token.
					q = 1.0
				}
				if q > bestQ {
					bestQ = q
					chosen = compressor
					chosenEncoding = encoding
				}
			}
		}
		if chosen == nil {
			return nil
		}

		fillHeader := func(encoding string) {
			respHdr[canonCompContentEncoding] = []string{encoding}
			respHdr[canonCompVary] = append(respHdr[canonCompVary], "Accept-Encoding")
			if vals := respHdr[canonCompETag]; len(vals) > 0 && vals[0] != "" {
				// after compress, etag should be weak etag
				if _, ok := strings.CutPrefix(vals[0], "W/"); !ok {
					respHdr[canonCompETag] = []string{"W/" + vals[0]}
				}
			}
		}

		if isStreamBody {
			// 压缩时清除content length
			delete(respHdr, canonCompContentLength)
			// 执行pipe之前先设置http响应头与状态码
			fillHeader(chosenEncoding)
			if c.StatusCode != 0 {
				c.Response.WriteHeader(c.StatusCode)
			}
			origResp := c.Response
			c.Response = &countingResponseWriter{
				ResponseWriter: origResp,
				ctx:            c,
			}
			err = chosen.Pipe(c)
			c.Response = origResp
			// 如果出错直接返回，此时也有可能已经开始写入数据，导致http后续无法再写入status code
			if err != nil {
				return err
			}
			// pipe 将数据直接转至原有的Response，因此设置committed为true
			c.Committed = true
			// 清除 response body
			c.Body = nil
			return nil
		}

		var levelBuf [1]int
		var levels []int
		if dynamicLevel != nil {
			levelBuf[0] = dynamicLevel(c, len(body), chosenEncoding)
			levels = levelBuf[:]
		}

		newBuf, e := chosen.Compress(body, levels...)
		// 如果压缩成功，则使用压缩数据
		// 失败则忽略(不修改原数据，仅触发error)
		if e != nil {
			c.Elton().EmitError(c, e)
		} else {
			fillHeader(chosenEncoding)
			c.BodyBuffer = newBuf
		}
		return nil
	}
}
