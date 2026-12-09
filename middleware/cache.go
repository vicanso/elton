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
	"context"
	"encoding/binary"
	jsonv2 "encoding/json/v2"
	"io"
	"math"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vicanso/elton/v2"
)

type CacheConfig struct {
	// Skipper skipper function
	Skipper elton.Skipper
	// Store cache store
	Store CacheStore
	// HitForPassTTL hit for pass ttl
	HitForPassTTL time.Duration
	// Compressor cache compressor
	Compressor CacheCompressor
	// GetKey get the key for request
	GetKey func(*elton.Context) string
	// VaryHeaders additional request header names appended to the default cache key (when GetKey is nil)
	VaryHeaders []string
	// DisableSingleflight disables singleflight coalescing on concurrent cache misses
	DisableSingleflight bool
	// Marshal marshal function for cache, if BodyBuffer is nil,
	// the body will be marshaled to body buffer. Defaults to Go 1.27 encoding/json/v2 MarshalWrite.
	Marshal func(any) ([]byte, error)
	// IgnoreHeaders ignore the headers for cache
	IgnoreHeaders []string
}

type CacheStatus uint8

const (
	// StatusUnknown unknown status
	StatusUnknown CacheStatus = iota
	// StatusHitForPass hit-for-pass status
	StatusHitForPass
	// StatusHit hit cache status
	StatusHit
)

type CacheStore interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Set(ctx context.Context, key string, data []byte, ttl time.Duration) error
}

const HeaderAge = "Age"
const HeaderXCache = "X-Cache"

// defaultIgnoreHeaders 序列化缓存响应时默认忽略的响应头：
// Content-Encoding/Content-Length 由缓存的压缩类型与body重新生成，
// Date/Age/X-Cache 每次命中时重新计算，Connection 属于连接级头不可缓存
var defaultIgnoreHeaders = []string{
	"Content-Encoding",
	"Content-Length",
	"Connection",
	"Date",
	HeaderAge,
	HeaderXCache,
}

var (
	canonCacheSetCookie   = textproto.CanonicalMIMEHeaderKey(elton.HeaderSetCookie)
	canonCacheControl     = textproto.CanonicalMIMEHeaderKey(elton.HeaderCacheControl)
	canonCacheAge         = textproto.CanonicalMIMEHeaderKey(HeaderAge)
	canonCacheEncoding    = textproto.CanonicalMIMEHeaderKey(elton.HeaderContentEncoding)
	canonCacheContentType = textproto.CanonicalMIMEHeaderKey(elton.HeaderContentType)
	canonCacheXCache      = textproto.CanonicalMIMEHeaderKey(HeaderXCache)
	canonCacheAcceptEnc   = textproto.CanonicalMIMEHeaderKey(elton.HeaderAcceptEncoding)
)

// IsPassCacheMethod is the method pass cache
func IsPassCacheMethod(reqMethod string) bool {
	if reqMethod != http.MethodGet && reqMethod != http.MethodHead {
		return true
	}
	return false
}

func isCacheable(c *elton.Context) (bool, int) {
	// 如果是流，则不缓存
	if c.IsReaderBody() {
		return false, -2
	}
	if _, ok := c.Body.(io.WriterTo); ok {
		return false, -2
	}
	// 如果有content-encoding，不缓存
	if v := c.Header()[canonCacheEncoding]; len(v) > 0 && v[0] != "" {
		return false, -2
	}
	// 如果未设置数据
	if c.StatusCode == 0 &&
		c.BodyBuffer == nil &&
		c.Body == nil {
		return false, -1
	}
	// 不可缓存
	cacheAge := GetCacheMaxAge(c.Header())
	return cacheAge > 0, cacheAge
}

func parseDirectiveDigits(s string) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	n := 0
	digits := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch < '0' || ch > '9' {
			break
		}
		d := int(ch - '0')
		if n > (math.MaxInt-d)/10 {
			return math.MaxInt, true
		}
		n = n*10 + d
		digits++
	}
	return n, digits > 0
}

// GetCacheMaxAge returns the age of cache,
// get value from cache-control(s-maxage or max-age) without allocations.
func GetCacheMaxAge(header http.Header) int {
	if header == nil {
		return 0
	}
	// 如果有设置cookie，则为不可缓存
	if v := header[canonCacheSetCookie]; len(v) > 0 && v[0] != "" {
		return 0
	}
	ccValues := header[canonCacheControl]
	if len(ccValues) == 0 {
		return 0
	}

	hasSMaxAge := false
	sMaxAge := 0
	hasMaxAge := false
	maxAge := 0

	for _, cc := range ccValues {
		if cc == "" {
			continue
		}
		rest := cc
		for rest != "" {
			var part string
			if comma := strings.IndexByte(rest, ','); comma >= 0 {
				part, rest = rest[:comma], rest[comma+1:]
			} else {
				part, rest = rest, ""
			}
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name, val, hasEq := strings.Cut(part, "=")
			name = strings.TrimSpace(name)
			if strings.EqualFold(name, "no-cache") ||
				strings.EqualFold(name, "no-store") ||
				strings.EqualFold(name, "private") {
				return 0
			}
			if !hasEq {
				continue
			}
			val = strings.TrimSpace(val)
			if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
				val = val[1 : len(val)-1]
			}
			if !hasSMaxAge && strings.EqualFold(name, "s-maxage") {
				if v, ok := parseDirectiveDigits(val); ok {
					sMaxAge = v
					hasSMaxAge = true
				}
				continue
			}
			if !hasMaxAge && strings.EqualFold(name, "max-age") {
				if v, ok := parseDirectiveDigits(val); ok {
					maxAge = v
					hasMaxAge = true
				}
			}
		}
	}

	result := 0
	if hasSMaxAge {
		result = sMaxAge
	} else if hasMaxAge {
		result = maxAge
	}

	// 如果有设置了 age 字段，则最大缓存时长减少
	if ageVals := header[canonCacheAge]; len(ageVals) > 0 && ageVals[0] != "" {
		v, _ := strconv.Atoi(ageVals[0])
		result -= v
	}

	return result
}

const (
	// 缓存状态字节数
	statusByteSize = 1
	// 创建时间保存的字节数(单位秒)
	createAtByteSize = 4
	// 状态码保存的字节数
	statusCodeByteSize = 2
	// 保存请求头长度的字节数
	headerBytesSize = 4
	// 响应数据压缩类型的字节数
	compressionBytesSize = 1
)

// 数据结构[状态(1字节), 创建时间(4字节), 状态码(2字节), 请求头长度(4字节), 请求头内容(N字节), 压缩类型(1字节) 响应内容(N字节)]
type CacheResponse struct {
	Status CacheStatus
	// 创建时间
	CreatedAt uint32
	// 状态码
	StatusCode int
	// 响应头
	Header http.Header
	// 响应数据压缩类型
	Compression CompressionType
	// 响应数据
	Body *bytes.Buffer
}

// hitForPassData hit-for-pass状态的预编码数据（仅1个状态字节），
// 所有不可缓存的URL共用此份数据
var hitForPassData = (&CacheResponse{
	Status: StatusHitForPass,
}).Bytes()

// Bytes converts the cache response to bytes
func (cp *CacheResponse) Bytes(ignoreHeaders ...string) []byte {
	// 只有hit的才需要保存后续的数据
	if cp.Status != StatusHit {
		return []byte{
			byte(cp.Status),
		}
	}
	headers := newHTTPHeadersWithExtraIgnore(cp.Header, ignoreHeaders, defaultIgnoreHeaders)
	headersLength := len(headers)
	// 1个字节保存状态
	// 4个字节保存创建时间
	// 2个字节保存status code
	// 4个字节保存http header长度
	// http header数据
	// 1个字节保存compression type
	// body 数据
	bodySize := 0
	if cp.Body != nil {
		bodySize = cp.Body.Len()
	}

	size := statusByteSize + createAtByteSize + statusCodeByteSize + headerBytesSize + headersLength + compressionBytesSize + bodySize

	buf := make([]byte, size)
	offset := 0

	buf[offset] = byte(cp.Status)
	offset += statusByteSize

	binary.BigEndian.PutUint32(buf[offset:], cp.CreatedAt)
	offset += createAtByteSize

	binary.BigEndian.PutUint16(buf[offset:], uint16(cp.StatusCode))
	offset += statusCodeByteSize

	binary.BigEndian.PutUint32(buf[offset:], uint32(len(headers)))
	offset += headerBytesSize

	if headersLength != 0 {
		copy(buf[offset:], headers)
		offset += headersLength
	}

	buf[offset] = byte(cp.Compression)
	offset += compressionBytesSize

	if bodySize != 0 {
		copy(buf[offset:], cp.Body.Bytes())
	}

	return buf
}

// GetBody returns the data match accept encoding
func (cp *CacheResponse) GetBody(acceptEncoding string, compressor CacheCompressor) (*bytes.Buffer, string, error) {
	if compressor != nil && cp.Compression == compressor.Compression() {
		encoding := compressor.Encoding()
		// client accept the encoding
		if strings.Contains(acceptEncoding, encoding) {
			return cp.Body, encoding, nil
		}
		// decompress
		data, err := compressor.Decompress(cp.Body)
		if err != nil {
			return nil, "", err
		}
		return data, "", nil
	}
	return cp.Body, "", nil
}

// SetBody sets body to http response, it will be matched accept-encoding
func (cp *CacheResponse) SetBody(c *elton.Context, compressor CacheCompressor) error {
	// 如果body不为空
	if cp.Body != nil && cp.Body.Len() != 0 {
		var acceptEnc string
		if c.Request.Header != nil {
			if vals := c.Request.Header[canonCacheAcceptEnc]; len(vals) > 0 {
				acceptEnc = vals[0]
			}
		}
		body, encoding, err := cp.GetBody(acceptEnc, compressor)
		if err != nil {
			return err
		}
		if encoding == "" {
			delete(c.Header(), canonCacheEncoding)
		} else {
			c.Header()[canonCacheEncoding] = []string{encoding}
		}
		c.BodyBuffer = body
	}
	return nil
}

// NewCacheResponse decodes the cache data to cache response,
// it's the reverse operation of CacheResponse.Bytes.
// 数据布局: [状态(1字节)][创建时间(4字节)][状态码(2字节)][请求头长度(4字节)][请求头内容(N字节)][压缩类型(1字节)][响应内容(N字节)]
// 对于hit-for-pass的缓存，只有状态字节。
// 若数据不完整（如自定义store返回损坏数据），返回StatusUnknown，按fetch处理。
func NewCacheResponse(data []byte) *CacheResponse {
	dataSize := len(data)
	// 无数据或无状态字节
	if dataSize < statusByteSize {
		return &CacheResponse{
			Status: StatusUnknown,
		}
	}
	// 定长头部（状态+创建时间+状态码+请求头长度）共11字节，
	// 不足时仅返回状态（hit-for-pass只写入状态字节）
	prefixSize := statusByteSize + createAtByteSize + statusCodeByteSize + headerBytesSize
	if dataSize < prefixSize {
		return &CacheResponse{
			Status: CacheStatus(data[0]),
		}
	}
	offset := 0

	status := data[offset]
	offset += statusByteSize

	createdAt := binary.BigEndian.Uint32(data[offset:])
	offset += createAtByteSize

	statusCode := binary.BigEndian.Uint16(data[offset:])
	offset += statusCodeByteSize

	size := int(binary.BigEndian.Uint32(data[offset:]))
	offset += headerBytesSize

	// 请求头长度来自数据本身，需校验剩余数据长度，
	// 避免损坏数据导致越界
	if dataSize < offset+size+compressionBytesSize {
		return &CacheResponse{
			Status: StatusUnknown,
		}
	}

	hs := HTTPHeaders(data[offset : offset+size])
	offset += size

	compression := data[offset]
	offset += compressionBytesSize

	body := data[offset:]

	return &CacheResponse{
		Status:      CacheStatus(status),
		CreatedAt:   createdAt,
		StatusCode:  int(statusCode),
		Header:      hs.Header(),
		Compression: CompressionType(compression),
		Body:        bytes.NewBuffer(body),
	}
}

// NewDefaultCache return a new cache middleware with brotli compress
func NewDefaultCache(store CacheStore) elton.Handler {
	return NewCache(CacheConfig{
		Store:      store,
		Compressor: NewCacheBrCompressor(),
	})
}

func cacheDefaultGetKey(c *elton.Context) string {
	// 默认处理不添加host
	return c.Request.Method + " " + c.Request.RequestURI
}

func makeCacheKeyFunc(varyHeaders []string) func(*elton.Context) string {
	if len(varyHeaders) == 0 {
		return cacheDefaultGetKey
	}
	canonVary := make([]string, len(varyHeaders))
	for i, h := range varyHeaders {
		canonVary[i] = textproto.CanonicalMIMEHeaderKey(h)
	}
	return func(c *elton.Context) string {
		var sb strings.Builder
		sb.Grow(64)
		sb.WriteString(c.Request.Method)
		sb.WriteByte(' ')
		sb.WriteString(c.Request.RequestURI)
		reqHdr := c.Request.Header
		for _, ch := range canonVary {
			sb.WriteByte(0)
			if reqHdr != nil {
				if vals := reqHdr[ch]; len(vals) > 0 {
					sb.WriteString(vals[0])
				}
			}
		}
		return sb.String()
	}
}

func getBodyBuffer(c *elton.Context, marshal func(any) ([]byte, error)) (*bytes.Buffer, error) {
	if c.BodyBuffer != nil {
		return c.BodyBuffer, nil
	}
	if marshal == nil {
		var buf bytes.Buffer
		if err := jsonv2.MarshalWrite(&buf, c.Body); err != nil {
			return nil, err
		}
		return &buf, nil
	}
	buf, err := marshal(c.Body)
	if err != nil {
		return nil, err
	}
	return bytes.NewBuffer(buf), nil
}

type cacheFlight struct {
	done   chan struct{}
	data   []byte
	shared bool
}

func serveCacheHitBytes(c *elton.Context, data []byte, compressor CacheCompressor) (CacheStatus, error) {
	dataSize := len(data)
	if dataSize < statusByteSize {
		return StatusUnknown, nil
	}
	prefixSize := statusByteSize + createAtByteSize + statusCodeByteSize + headerBytesSize
	if dataSize < prefixSize {
		return CacheStatus(data[0]), nil
	}
	status := CacheStatus(data[0])
	if status != StatusHit {
		return status, nil
	}
	offset := statusByteSize
	createdAt := binary.BigEndian.Uint32(data[offset:])
	offset += createAtByteSize
	statusCode := int(binary.BigEndian.Uint16(data[offset:]))
	offset += statusCodeByteSize
	hdrSize := int(binary.BigEndian.Uint32(data[offset:]))
	offset += headerBytesSize

	if dataSize < offset+hdrSize+compressionBytesSize {
		return StatusUnknown, nil
	}
	hs := HTTPHeaders(data[offset : offset+hdrSize])
	offset += hdrSize
	compression := CompressionType(data[offset])
	offset += compressionBytesSize
	body := data[offset:]

	respHdr := c.Header()
	respHdr[canonCacheXCache] = []string{"hit"}
	age := uint32(time.Now().Unix()) - createdAt
	respHdr[canonCacheAge] = []string{strconv.Itoa(int(age))}
	c.StatusCode = statusCode
	delete(respHdr, canonCacheControl)
	hs.mergeTo(respHdr)

	if len(body) != 0 {
		if compressor != nil && compression == compressor.Compression() {
			encoding := compressor.Encoding()
			var acceptEnc string
			if c.Request.Header != nil {
				if vals := c.Request.Header[canonCacheAcceptEnc]; len(vals) > 0 {
					acceptEnc = vals[0]
				}
			}
			if strings.Contains(acceptEnc, encoding) {
				respHdr[canonCacheEncoding] = []string{encoding}
				buf := c.AcquireBodyBuffer()
				buf.Write(body)
				return StatusHit, nil
			}
			// Decompress directly from slice via bytes.NewBuffer (zero extra copy).
			decompressed, err := compressor.Decompress(bytes.NewBuffer(body))
			if err != nil {
				return StatusHit, err
			}
			delete(respHdr, canonCacheEncoding)
			c.BodyBuffer = decompressed
			return StatusHit, nil
		}
		delete(respHdr, canonCacheEncoding)
		buf := c.AcquireBodyBuffer()
		buf.Write(body)
	}
	return StatusHit, nil
}

// NewCache return a new cache middleware.
//
// 缓存为三态状态机：
//   - fetch: 缓存无数据，执行后续中间件获取响应。若响应可缓存
//     （Cache-Control 带 max-age/s-maxage 且无 Set-Cookie），则以 hit 状态存储；
//     否则存储 hit-for-pass 标记（TTL为HitForPassTTL）。
//   - hit: 命中缓存，直接以缓存数据响应，不再执行后续中间件。
//   - hit-for-pass: 此前已确认该URL响应不可缓存，直接透传至后续中间件，
//     避免在TTL内反复尝试缓存判定。
//
// 默认开启安全 Singleflight：并发 miss 同 key 时仅首个请求回源，且仅当回源结果
// 为可缓存的 StatusHit 时才共享给等待者；若为 hit-for-pass（如 Set-Cookie/private）
// 或回源出错/panic，等待者各自独立回源。可通过 DisableSingleflight 关闭。
//
// 仅 GET/HEAD 请求走缓存逻辑，其它method直接透传。
func NewCache(config CacheConfig) elton.Handler {
	skipper := getSkipper(config.Skipper)
	store := config.Store
	if store == nil {
		panic("require store for cache")
	}
	hitForPassTTL := 5 * time.Minute
	if config.HitForPassTTL > 0 {
		hitForPassTTL = config.HitForPassTTL
	}
	getKey := config.GetKey
	if getKey == nil {
		getKey = makeCacheKeyFunc(config.VaryHeaders)
	}
	marshal := config.Marshal
	ignoreHeaders := config.IgnoreHeaders
	compressor := config.Compressor
	singleflightEnabled := !config.DisableSingleflight

	var flightsMu sync.Mutex
	var flights map[string]*cacheFlight
	if singleflightEnabled {
		flights = make(map[string]*cacheFlight)
	}

	fetchAndStore := func(ctx context.Context, c *elton.Context, key string, flight *cacheFlight) error {
		c.Header()[canonCacheXCache] = []string{"fetch"}
		err := c.Next()
		if err != nil {
			return err
		}
		cacheable, cacheAge := isCacheable(c)
		// 不可缓存：绝对不通过 singleflight 共享给其他等待者
		if !cacheable {
			return store.Set(ctx, key, hitForPassData, hitForPassTTL)
		}

		buffer, err := getBodyBuffer(c, marshal)
		if err != nil {
			return err
		}
		compressionType := CompressionNone
		if compressor != nil {
			var ct string
			if v := c.Header()[canonCacheContentType]; len(v) > 0 {
				ct = v[0]
			}
			if compressor.IsValid(ct, buffer.Len()) {
				// 符合压缩条件
				buffer, compressionType, err = compressor.Compress(buffer)
				if err != nil {
					return err
				}
			}
		}

		cacheResp := &CacheResponse{
			// 状态设置为hit
			Status:      StatusHit,
			Compression: compressionType,
			CreatedAt:   uint32(time.Now().Unix()),
			StatusCode:  c.StatusCode,
			Header:      c.Header(),
			Body:        buffer,
		}
		data := cacheResp.Bytes(ignoreHeaders...)
		// 如果想忽略store的错误，则自定义store时，
		// 不要返回出错则可
		err = store.Set(ctx, key, data, time.Duration(cacheAge)*time.Second)
		if err != nil {
			return err
		}
		if flight != nil {
			flight.data = data
			flight.shared = true
		}
		return cacheResp.SetBody(c, compressor)
	}

	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		if IsPassCacheMethod(c.Request.Method) {
			return c.Next()
		}
		ctx := c.Context()
		key := getKey(c)
		data, err := store.Get(ctx, key)
		if err != nil {
			return err
		}
		status, hitErr := serveCacheHitBytes(c, data, compressor)
		if hitErr != nil {
			return hitErr
		}
		switch status {
		case StatusHitForPass:
			c.Header()[canonCacheXCache] = []string{"hit-for-pass"}
			return c.Next()
		case StatusHit:
			return nil
		}

		if !singleflightEnabled {
			return fetchAndStore(ctx, c, key, nil)
		}

		flightsMu.Lock()
		if existing, ok := flights[key]; ok {
			flightsMu.Unlock()
			select {
			case <-existing.done:
			case <-ctx.Done():
				return ctx.Err()
			}
			if existing.shared {
				sharedStatus, sErr := serveCacheHitBytes(c, existing.data, compressor)
				if sErr != nil {
					return sErr
				}
				if sharedStatus == StatusHit {
					return nil
				}
			}
			// Leader produced hit-for-pass, error, or panic: independently call downstream.
			c.Header()[canonCacheXCache] = []string{"fetch"}
			return c.Next()
		}

		f := &cacheFlight{done: make(chan struct{})}
		flights[key] = f
		flightsMu.Unlock()

		defer func() {
			flightsMu.Lock()
			if flights[key] == f {
				delete(flights, key)
			}
			flightsMu.Unlock()
			close(f.done)
		}()

		return fetchAndStore(ctx, c, key, f)
	}
}
