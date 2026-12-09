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
	"io"
	"net/http"
	"net/textproto"
	"os"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/vicanso/elton/v2"
)

const (
	host             = "host"
	method           = "method"
	path             = "path"
	proto            = "proto"
	query            = "query"
	remote           = "remote"
	realIP           = "real-ip"
	clientIP         = "client-ip"
	scheme           = "scheme"
	uri              = "uri"
	referer          = "referer"
	userAgent        = "userAgent"
	when             = "when"
	whenISO          = "when-iso"
	whenUTCISO       = "when-utc-iso"
	whenUnix         = "when-unix"
	whenISOMs        = "when-iso-ms"
	whenUTCISOMs     = "when-utc-iso-ms"
	size             = "size"
	sizeHuman        = "size-human"
	status           = "status"
	latency          = "latency"
	latencyMs        = "latency-ms"
	cookie           = "cookie"
	payloadSize      = "payload-size"
	payloadSizeHuman = "payload-size-human"
	requestHeader    = "requestHeader"
	responseHeader   = "responseHeader"
	ctx              = "context"
	httpProto        = "HTTP"
	httpsProto       = "HTTPS"
	// get from env
	env = "env"

	kbytes = 1024
	mbytes = 1024 * 1024

	// LoggerCommon combined log format
	LoggerCombined = `{remote} {when-iso} "{method} {uri} {proto}" {status} {size-human} "{referer}" "{userAgent}"`
	// LoggerCommon common log format
	LoggerCommon = `{remote} {when-iso} "{method} {uri} {proto}" {status} {size-human}`
	// LoggerShort short log format
	LoggerShort = `{remote} {method} {uri} {proto} {status} {size-human} - {latency-ms} ms`
	// LoggerTiny tiny log format
	LoggerTiny = `{method} {uri} {status} {size-human} - {latency-ms} ms`
)

type (
	// LoggerTag logger tag
	LoggerTag struct {
		category string
		data     string
	}
	// OnLog on log function
	OnLog func(string, *elton.Context)
	// LoggerConfig logger config
	LoggerConfig struct {
		// DefaultFill default fill for empty value
		DefaultFill string
		Format      string
		OnLog       OnLog
		Skipper     elton.Skipper
	}
)

var (
	loggerTagReg = regexp.MustCompile(`\{[\S]+?\}`)

	canonLogReferer   = textproto.CanonicalMIMEHeaderKey("Referer")
	canonLogUserAgent = textproto.CanonicalMIMEHeaderKey("User-Agent")
)

type cachedTimeSec struct {
	sec    int64
	iso    string
	utcISO string
	rfc    string
}

var cachedLogTimeSec atomic.Pointer[cachedTimeSec]

func getCachedTimeSec(now time.Time) *cachedTimeSec {
	sec := now.Unix()
	if cur := cachedLogTimeSec.Load(); cur != nil && cur.sec == sec {
		return cur
	}
	next := &cachedTimeSec{
		sec:    sec,
		iso:    now.Format(time.RFC3339),
		utcISO: now.UTC().Format("2006-01-02T15:04:05Z"),
		rfc:    now.Format(time.RFC1123Z),
	}
	cachedLogTimeSec.Store(next)
	return next
}

// byteSliceToString converts a []byte to string without a heap allocation.
func byteSliceToString(b []byte) string {
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// appendScaledHundredths formats (size * 100 / unit) rounded half-up with up to 2 trimmed decimals.
func appendScaledHundredths(dst []byte, size, unit int64) []byte {
	hundredths := (size*100 + unit/2) / unit
	whole := hundredths / 100
	frac := hundredths % 100
	dst = strconv.AppendInt(dst, whole, 10)
	if frac == 0 {
		return dst
	}
	dst = append(dst, '.')
	if frac < 10 {
		dst = append(dst, '0', byte('0'+frac))
		return dst
	}
	dst = append(dst, byte('0'+frac/10))
	if rem := frac % 10; rem != 0 {
		dst = append(dst, byte('0'+rem))
	}
	return dst
}

func appendHumanReadableSize64(dst []byte, size int64) []byte {
	if size < kbytes {
		dst = strconv.AppendInt(dst, size, 10)
		return append(dst, 'B')
	}
	if size < mbytes {
		dst = appendScaledHundredths(dst, size, kbytes)
		return append(dst, 'K', 'B')
	}
	dst = appendScaledHundredths(dst, size, mbytes)
	return append(dst, 'M', 'B')
}

func appendHumanReadableSize(dst []byte, size int) []byte {
	return appendHumanReadableSize64(dst, int64(size))
}

// getHumanReadableSize get the size for human
func getHumanReadableSize(size int) string {
	var buf [32]byte
	return string(appendHumanReadableSize(buf[:0], size))
}

// getTimeConsuming 获取使用耗时(ms)
func getTimeConsuming(startedAt time.Time) int {
	return int(time.Since(startedAt) / time.Millisecond)
}

// parseLoggerTags 将日志格式字符串解析为tag列表。
// 格式中 {xxx} 为动态tag，其余字面文本解析为fill tag原样输出。
// tag支持以下前缀迷你语法：
//   - ~name  : 请求cookie的值，如 {~sid}
//   - >name  : 请求头的值，如 {>X-Request-Id}
//   - <name  : 响应头的值，如 {<X-Response-Id}
//   - :name  : context store中的值（c.Set保存的字符串），如 {:userId}
//   - $name  : 环境变量的值，如 {$HOSTNAME}
//   - 其它   : 内置tag，全集见 getLoggerTagValue：
//     host method path proto query remote real-ip client-ip scheme uri
//     referer userAgent when when-iso when-utc-iso when-unix when-iso-ms
//     when-utc-iso-ms size size-human status latency latency-ms cookie
//     payload-size payload-size-human
func parseLoggerTags(desc []byte) []*LoggerTag {
	reg := loggerTagReg

	index := 0
	arr := make([]*LoggerTag, 0)
	fillCategory := "fill"
	for {
		result := reg.FindIndex(desc[index:])
		if result == nil {
			break
		}
		start := index + result[0]
		end := index + result[1]
		if start != index {
			arr = append(arr, &LoggerTag{
				category: fillCategory,
				data:     byteSliceToString(desc[index:start]),
			})
		}
		k := desc[start+1 : end-1]
		switch k[0] {
		case byte('~'):
			arr = append(arr, &LoggerTag{
				category: cookie,
				data:     byteSliceToString(k[1:]),
			})
		case byte('>'):
			arr = append(arr, &LoggerTag{
				category: requestHeader,
				data:     byteSliceToString(k[1:]),
			})
		case byte('<'):
			arr = append(arr, &LoggerTag{
				category: responseHeader,
				data:     byteSliceToString(k[1:]),
			})
		case byte(':'):
			arr = append(arr, &LoggerTag{
				category: ctx,
				data:     byteSliceToString(k[1:]),
			})
		case byte('$'):
			arr = append(arr, &LoggerTag{
				category: env,
				data:     os.Getenv(string(k[1:])),
			})
		default:
			arr = append(arr, &LoggerTag{
				category: byteSliceToString(k),
				data:     "",
			})
		}
		index = result[1] + index
	}
	if index < len(desc) {
		arr = append(arr, &LoggerTag{
			category: fillCategory,
			data:     byteSliceToString(desc[index:]),
		})
	}
	return arr
}

// appendLoggerTagValue appends the formatted tag value into dst without per-tag heap strings.
func appendLoggerTagValue(dst []byte, c *elton.Context, tag *LoggerTag, startedAt time.Time, defaultFill string) []byte {
	var str string
	switch tag.category {
	case host:
		str = c.Request.Host
	case method:
		str = c.Request.Method
	case path:
		str = c.Request.URL.Path
		if str == "" {
			str = "/"
		}
	case proto:
		str = c.Request.Proto
	case query:
		str = c.Request.URL.RawQuery
	case remote:
		str = c.Request.RemoteAddr
	case realIP:
		str = c.RealIP()
	case clientIP:
		str = c.ClientIP()
	case scheme:
		if c.Request.TLS != nil {
			str = httpsProto
		} else {
			str = httpProto
		}
	case uri:
		str = c.Request.RequestURI
	case cookie:
		if ck, err := c.Cookie(tag.data); err == nil {
			str = ck.Value
		}
	case requestHeader:
		str = c.Request.Header.Get(tag.data)
	case responseHeader:
		str = c.GetHeader(tag.data)
	case ctx:
		str = elton.GetContextValue[string](c, tag.data)
	case referer:
		if c.Request.Header != nil {
			if vals := c.Request.Header[canonLogReferer]; len(vals) > 0 {
				str = vals[0]
			}
		}
	case userAgent:
		if c.Request.Header != nil {
			if vals := c.Request.Header[canonLogUserAgent]; len(vals) > 0 {
				str = vals[0]
			}
		}
	case when:
		return append(dst, getCachedTimeSec(time.Now()).rfc...)
	case whenISO:
		return append(dst, getCachedTimeSec(time.Now()).iso...)
	case whenUTCISO:
		return append(dst, getCachedTimeSec(time.Now()).utcISO...)
	case whenISOMs:
		return time.Now().AppendFormat(dst, "2006-01-02T15:04:05.999Z07:00")
	case whenUTCISOMs:
		return time.Now().UTC().AppendFormat(dst, "2006-01-02T15:04:05.999Z")
	case whenUnix:
		return strconv.AppendInt(dst, time.Now().Unix(), 10)
	case status:
		statusCode := c.StatusCode
		if statusCode == 0 {
			statusCode = http.StatusOK
		}
		return strconv.AppendInt(dst, int64(statusCode), 10)
	case payloadSize:
		return strconv.AppendInt(dst, int64(len(c.RequestBody)), 10)
	case payloadSizeHuman:
		return appendHumanReadableSize(dst, len(c.RequestBody))
	case size:
		wb := c.WrittenBytes()
		if wb > 0 {
			return strconv.AppendInt(dst, wb, 10)
		}
		if _, isWT := c.Body.(io.WriterTo); isWT || c.IsReaderBody() {
			return append(dst, '-')
		}
		return append(dst, '0')
	case sizeHuman:
		wb := c.WrittenBytes()
		if wb > 0 {
			return appendHumanReadableSize64(dst, wb)
		}
		if _, isWT := c.Body.(io.WriterTo); isWT || c.IsReaderBody() {
			return append(dst, '-')
		}
		return append(dst, "0B"...)
	case latency:
		str = time.Since(startedAt).String()
	case latencyMs:
		return strconv.AppendInt(dst, int64(getTimeConsuming(startedAt)), 10)
	default:
		str = tag.data
	}
	if str == "" {
		str = defaultFill
	}
	return append(dst, str...)
}

// formatLog 格式化访问日志信息
func formatLog(c *elton.Context, tags []*LoggerTag, startedAt time.Time, defaultFill string) string {
	var stackBuf [256]byte
	buf := stackBuf[:0]
	for _, tag := range tags {
		buf = appendLoggerTagValue(buf, c, tag, startedAt, defaultFill)
	}
	return string(buf)
}

// NewLogger returns a new logger middleware, it can log the field of query string, header, cookie and context.
// Format的tag语法见 parseLoggerTags，预置格式有 LoggerCombined/LoggerCommon/LoggerShort/LoggerTiny。
// It will throw a panic if the Format is empty.
// It will throw a panic if the OnLog function is nil.
func NewLogger(config LoggerConfig) elton.Handler {
	if config.Format == "" {
		panic("logger require format")
	}
	if config.OnLog == nil {
		panic("logger require on log function")
	}
	tags := parseLoggerTags([]byte(config.Format))
	skipper := getSkipper(config.Skipper)
	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		startedAt := time.Now()
		err := c.Next()
		str := formatLog(c, tags, startedAt, config.DefaultFill)
		config.OnLog(str, c)
		return err
	}
}
