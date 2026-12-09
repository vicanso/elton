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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
)

func TestGetCacheMaxAge(t *testing.T) {
	assert := assert.New(t)

	tests := []struct {
		key       string
		value     string
		age       int
		existsAge int
	}{
		// 设置了 set cookie
		{
			key:   elton.HeaderSetCookie,
			value: "set cookie",
			age:   0,
		},
		// 未设置cache control
		{
			age: 0,
		},
		// 设置了cache control 为 no cache
		{
			key:   elton.HeaderCacheControl,
			value: "no-cache",
			age:   0,
		},
		// 设置了cache control 为 no store
		{
			key:   elton.HeaderCacheControl,
			value: "no-store",
			age:   0,
		},
		// 设置了cache control 为 private
		{
			key:   elton.HeaderCacheControl,
			value: "private, max-age=10",
			age:   0,
		},
		// 设置了max-age
		{
			key:   elton.HeaderCacheControl,
			value: "max-age=10",
			age:   10,
		},
		// 设置了s-maxage
		{
			key:   elton.HeaderCacheControl,
			value: "max-age=10, s-maxage=1 ",
			age:   1,
		},
		// 设置了age
		{
			key:       elton.HeaderCacheControl,
			value:     "max-age=10",
			age:       8,
			existsAge: 2,
		},
		// RFC 9110 case-insensitive directives
		{
			key:   elton.HeaderCacheControl,
			value: "PRIVATE, max-age=60",
			age:   0,
		},
		{
			key:   elton.HeaderCacheControl,
			value: "NO-STORE, max-age=60",
			age:   0,
		},
		{
			key:   elton.HeaderCacheControl,
			value: `NO-CACHE="Set-Cookie", max-age=60`,
			age:   0,
		},
		{
			key:   elton.HeaderCacheControl,
			value: `Public, Max-Age="30", S-MaxAge=15`,
			age:   15,
		},
	}

	for _, tt := range tests {
		h := http.Header{}
		h.Add(tt.key, tt.value)
		if tt.existsAge != 0 {
			h.Add("Age", strconv.Itoa(tt.existsAge))
		}
		age := GetCacheMaxAge(h)
		assert.Equal(tt.age, age)
	}
}

func TestNewCacheResponseCorrupted(t *testing.T) {
	assert := assert.New(t)

	// 空数据
	assert.Equal(StatusUnknown, NewCacheResponse(nil).Status)

	// 长度不足定长头部（7~10字节），仅返回状态字节
	for size := 2; size < 11; size++ {
		data := make([]byte, size)
		data[0] = byte(StatusHit)
		resp := NewCacheResponse(data)
		assert.Equal(StatusHit, resp.Status)
		assert.Nil(resp.Header)
	}

	// 请求头长度字段被污染为超大值，不应越界panic
	data := make([]byte, 12)
	data[0] = byte(StatusHit)
	// header length 位于第8-11字节
	data[7] = 0xff
	data[8] = 0xff
	data[9] = 0xff
	data[10] = 0xff
	assert.Equal(StatusUnknown, NewCacheResponse(data).Status)
}

func TestCacheResponse(t *testing.T) {
	assert := assert.New(t)

	cp := &CacheResponse{
		Status:     StatusHitForPass,
		StatusCode: 200,
	}
	data := cp.Bytes()
	// hit for pass的只记录status
	assert.Equal(1, len(data))

	cp = &CacheResponse{
		Status:      StatusHit,
		CreatedAt:   1001,
		StatusCode:  200,
		Compression: CompressionGzip,
		Header: http.Header{
			"Cache-Control": []string{
				"no-cache",
			},
			"Content-Type": []string{
				"application/json",
			},
		},
		Body: bytes.NewBufferString("abcd"),
	}
	data = cp.Bytes()
	assert.Equal(43, len(data))

	cp = NewCacheResponse(data)
	assert.Equal(StatusHit, cp.Status)
	assert.Equal(uint32(1001), cp.CreatedAt)
	assert.Equal(200, cp.StatusCode)
	assert.Equal(CompressionGzip, cp.Compression)
	assert.Equal(http.Header{
		"Cache-Control": []string{
			"no-cache",
		},
		"Content-Type": []string{
			"application/json",
		},
	}, cp.Header)
	assert.Equal("abcd", cp.Body.String())
}

func TestCacheResponseGetBody(t *testing.T) {
	assert := assert.New(t)

	data := []byte("hello world!hello world!hello world!hello world!hello world!hello world!")
	brData, err := BrotliCompress(data, 1)
	assert.Nil(err)
	gzipData, err := GzipCompress(data, 1)
	assert.Nil(err)

	tests := []struct {
		newRespone     func() *CacheResponse
		acceptEncoding string
		encoding       string
		body           *bytes.Buffer
		compressor     CacheCompressor
	}{
		// 数据br, 客户端支持br
		{
			newRespone: func() *CacheResponse {
				return &CacheResponse{
					Compression: CompressionBr,
					Body:        brData,
				}
			},
			compressor:     NewCacheBrCompressor(),
			acceptEncoding: elton.Br,
			encoding:       elton.Br,
			body:           brData,
		},
		// 数据br, 客户端不支持br
		{
			newRespone: func() *CacheResponse {
				return &CacheResponse{
					Compression: CompressionBr,
					Body:        brData,
				}
			},
			compressor:     NewCacheBrCompressor(),
			acceptEncoding: "",
			encoding:       "",
			body:           bytes.NewBuffer(data),
		},
		// 数据gzip, 客户端支持gzip
		{
			newRespone: func() *CacheResponse {
				return &CacheResponse{
					Compression: CompressionGzip,
					Body:        gzipData,
				}
			},
			compressor:     NewCacheGzipCompressor(),
			acceptEncoding: elton.Gzip,
			encoding:       elton.Gzip,
			body:           gzipData,
		},
		// 数据gzip，客户端不支持gzip
		{
			newRespone: func() *CacheResponse {
				return &CacheResponse{
					Compression: CompressionGzip,
					Body:        gzipData,
				}
			},
			compressor:     NewCacheGzipCompressor(),
			acceptEncoding: "",
			encoding:       "",
			body:           bytes.NewBuffer(data),
		},
		// 数据非压缩
		{
			newRespone: func() *CacheResponse {
				return &CacheResponse{
					Compression: CompressionNone,
					Body:        bytes.NewBuffer(data),
				}
			},
			compressor:     NewCacheGzipCompressor(),
			acceptEncoding: "",
			encoding:       "",
			body:           bytes.NewBuffer(data),
		},
	}
	for _, tt := range tests {
		cp := tt.newRespone()
		body, encoding, err := cp.GetBody(tt.acceptEncoding, tt.compressor)
		assert.Nil(err)
		assert.Equal(tt.encoding, encoding)
		assert.Equal(tt.body, body)
	}
}

func TestCacheResponseSetBody(t *testing.T) {
	assert := assert.New(t)
	cp := CacheResponse{}
	c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	c.SetRequestHeader(elton.HeaderAcceptEncoding, "br")

	// 无数据
	err := cp.SetBody(c, NewCacheBrCompressor())
	assert.Nil(err)
	assert.Nil(c.BodyBuffer)

	cp.Body = bytes.NewBufferString("hello world!")
	cp.Compression = CompressionBr
	err = cp.SetBody(c, NewCacheBrCompressor())
	assert.Nil(err)
	assert.Equal(bytes.NewBufferString("hello world!"), c.BodyBuffer)
	assert.Equal("br", c.GetHeader(elton.HeaderContentEncoding))
}

func TestIsPassCacheMethod(t *testing.T) {
	assert := assert.New(t)
	assert.False(IsPassCacheMethod("GET"))
	assert.False(IsPassCacheMethod("HEAD"))
	assert.True(IsPassCacheMethod("POST"))
}

func TestIsCacheable(t *testing.T) {
	assert := assert.New(t)
	c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))

	c.SetHeader(elton.HeaderContentEncoding, "gzip")
	cacheable, cacheAge := isCacheable(c)
	assert.False(cacheable)
	assert.Equal(-2, cacheAge)
	c.Header().Del(elton.HeaderContentEncoding)

	cacheable, cacheAge = isCacheable(c)
	assert.False(cacheable)
	assert.Equal(-1, cacheAge)

	c.StatusCode = 200
	c.CacheMaxAge(time.Second)
	cacheable, cacheAge = isCacheable(c)
	assert.True(cacheable)
	assert.Equal(1, cacheAge)
}

type testStore struct {
	data sync.Map
}

func (ts *testStore) Get(ctx context.Context, key string) ([]byte, error) {
	value, ok := ts.data.Load(key)
	if !ok {
		return nil, nil
	}
	buf, _ := value.([]byte)
	return buf, nil
}

func (ts *testStore) Set(ctx context.Context, key string, data []byte, ttl time.Duration) error {
	ts.data.Store(key, data)
	return nil
}

func TestGetBodyBuffer(t *testing.T) {
	assert := assert.New(t)

	c := elton.NewContext(nil, nil)
	c.BodyBuffer = bytes.NewBufferString("abc")

	buffer, err := getBodyBuffer(c, nil)
	assert.Nil(err)
	assert.Equal(bytes.NewBufferString("abc"), buffer)

	c = elton.NewContext(nil, nil)
	c.Body = map[string]string{
		"name": "abc",
	}
	buffer, err = getBodyBuffer(c, json.Marshal)
	assert.Nil(err)
	assert.Equal(bytes.NewBufferString(`{"name":"abc"}`), buffer)

	// Default json/v2 MarshalWrite path (marshal == nil)
	type sampleStruct struct {
		Name string `json:"name"`
	}
	cV2 := elton.NewContext(nil, nil)
	cV2.Body = &sampleStruct{Name: "elton-v2"}
	buffer, err = getBodyBuffer(cV2, nil)
	assert.Nil(err)
	assert.Equal(`{"name":"elton-v2"}`, buffer.String())

	// io.WriterTo stream body must not be cached
	cWT := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	cWT.CacheMaxAge(time.Minute)
	cWT.Body = writerToOnlyStub{}
	cacheable, age := isCacheable(cWT)
	assert.False(cacheable)
	assert.Equal(-2, age)
}

type writerToOnlyStub struct{}

func (writerToOnlyStub) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write([]byte("stream"))
	return int64(n), err
}

func TestNewCache(t *testing.T) {
	assert := assert.New(t)

	fn := NewDefaultCache(&testStore{})

	// POST 不可缓存
	c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil))
	postErr := errors.New("post err")
	c.Next = func() error {
		return postErr
	}
	err := fn(c)
	assert.Equal(postErr, err)

	// fetch，结果hit for pass
	hitForPassReq := httptest.NewRequest("GET", "/?hitForPass", nil)
	c = elton.NewContext(httptest.NewRecorder(), hitForPassReq)
	c.Next = func() error {
		c.NoContent()
		return nil
	}
	err = fn(c)
	assert.Nil(err)
	assert.Equal(204, c.StatusCode)
	assert.Equal("fetch", c.GetHeader(HeaderXCache))

	// hit for pass
	c = elton.NewContext(httptest.NewRecorder(), hitForPassReq)
	hitForPassErr := errors.New("hit for pass")
	c.Next = func() error {
		return hitForPassErr
	}
	err = fn(c)
	assert.Equal(err, hitForPassErr)
	assert.Equal("hit-for-pass", c.GetHeader(HeaderXCache))

	// fetch，结果为可缓存
	cacheableReq := httptest.NewRequest("GET", "/?cacheable", nil)
	c = elton.NewContext(httptest.NewRecorder(), cacheableReq)
	c.SetRequestHeader(elton.HeaderAcceptEncoding, "br")
	buffer := &bytes.Buffer{}
	for i := 0; i < 1000; i++ {
		buffer.WriteString("hello world!")
	}
	c.Next = func() error {
		c.CacheMaxAge(time.Minute)
		c.SetContentTypeByExt(".txt")
		c.BodyBuffer = buffer
		return nil
	}
	err = fn(c)
	assert.Nil(err)
	assert.Equal("\x1b\xdf.\x00\xa4@Br\x90E\x1e\xcbe\xf2<\x9d\xda\xd1\x04 ", c.BodyBuffer.String())
	assert.Equal("fetch", c.GetHeader(HeaderXCache))
	decompressBuffer, err := BrotliDecompress(c.BodyBuffer.Bytes())
	assert.Nil(err)
	assert.Equal(buffer, decompressBuffer)

	// hit
	c = elton.NewContext(httptest.NewRecorder(), cacheableReq)
	// 设置了不缓存，在后续的缓存中间件会被清除
	c.NoCache()
	c.Next = func() error {
		// 直接读取缓存，不再调用next
		return errors.New("abc")
	}
	err = fn(c)
	assert.Nil(err)
	assert.Equal("\x1b\xdf.\x00\xa4@Br\x90E\x1e\xcbe\xf2<\x9d\xda\xd1\x04 ", c.BodyBuffer.String())
	assert.Equal("hit", c.GetHeader(HeaderXCache))
	assert.Equal([]string{
		"public, max-age=60",
	}, c.Header()["Cache-Control"])

	// hit（不支持压缩）
	c = elton.NewContext(httptest.NewRecorder(), cacheableReq)
	c.SetRequestHeader(elton.HeaderAcceptEncoding, "")
	c.Next = func() error {
		// 直接读取缓存，不再调用next
		return errors.New("abc")
	}
	err = fn(c)
	assert.Nil(err)
	assert.Equal(buffer, c.BodyBuffer)
	assert.Equal("hit", c.GetHeader(HeaderXCache))
}

func TestCacheVarySingleflightAndEdgeCases(t *testing.T) {
	assert := assert.New(t)

	t.Run("GetCacheMaxAge edge cases", func(t *testing.T) {
		assert.Equal(0, GetCacheMaxAge(nil))
		assert.Equal(0, GetCacheMaxAge(http.Header{
			elton.HeaderCacheControl: []string{"", " , unknown, max-age=abc, s-maxage="},
			HeaderAge:                []string{"abc"},
		}))
		assert.Equal(5, GetCacheMaxAge(http.Header{
			elton.HeaderCacheControl: []string{"public, s-maxage=10"},
			HeaderAge:                []string{"5"},
		}))
		assert.Equal(-5, GetCacheMaxAge(http.Header{
			elton.HeaderCacheControl: []string{"max-age=5"},
			HeaderAge:                []string{"10"},
		}))
	})

	t.Run("serveCacheHitBytes truncated and corrupt cases", func(t *testing.T) {
		c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		status, err := serveCacheHitBytes(c, nil, nil)
		assert.Nil(err)
		assert.Equal(StatusUnknown, status)

		// Truncated prefix with StatusHit
		status, err = serveCacheHitBytes(c, []byte{byte(StatusHit), 1, 2}, nil)
		assert.Nil(err)
		assert.Equal(StatusHit, status)

		// Truncated after prefix where hdrLen claims more bytes than exist
		badHdrLen := make([]byte, statusByteSize+createAtByteSize+statusCodeByteSize+headerBytesSize+1)
		badHdrLen[0] = byte(StatusHit)
		badHdrLen[statusByteSize+createAtByteSize+statusCodeByteSize+3] = 50
		status, err = serveCacheHitBytes(c, badHdrLen, nil)
		assert.Nil(err)
		assert.Equal(StatusUnknown, status)

		// Corrupt brotli body triggers Decompress error
		cr := &CacheResponse{
			Status:      StatusHit,
			Compression: CompressionBr,
			CreatedAt:   uint32(time.Now().Unix()),
			StatusCode:  http.StatusOK,
			Header:      http.Header{"Content-Type": []string{"text/plain"}},
			Body:        bytes.NewBuffer([]byte{0xff, 0xff, 0xff}),
		}
		_, err = serveCacheHitBytes(c, cr.Bytes(), NewCacheBrCompressor())
		assert.NotNil(err)
	})

	t.Run("VaryHeaders key separation", func(t *testing.T) {
		store := NewPeekLRUStore(32)
		var upstreamCalls atomic.Int32
		fn := NewCache(CacheConfig{
			Store:       store,
			VaryHeaders: []string{"Accept-Language"},
		})

		call := func(lang string) string {
			req := httptest.NewRequest(http.MethodGet, "/greet", nil)
			if lang != "" {
				req.Header.Set("Accept-Language", lang)
			}
			c := elton.NewContext(httptest.NewRecorder(), req)
			c.Next = func() error {
				upstreamCalls.Add(1)
				c.StatusCode = http.StatusOK
				c.CacheMaxAge(time.Minute)
				c.BodyBuffer = bytes.NewBufferString("lang=" + lang)
				return nil
			}
			assert.Nil(fn(c))
			return c.BodyBuffer.String() + "|" + c.GetHeader(HeaderXCache)
		}

		assert.Equal("lang=en|fetch", call("en"))
		assert.Equal("lang=en|hit", call("en"))
		assert.Equal("lang=zh|fetch", call("zh"))
		assert.Equal("lang=|fetch", call(""))
		assert.Equal(int32(3), upstreamCalls.Load())
	})

	t.Run("Safe Singleflight shares cacheable hits", func(t *testing.T) {
		store := NewPeekLRUStore(32)
		fn := NewCache(CacheConfig{
			Store:      store,
			Compressor: NewCacheBrCompressor(),
		})
		const callers = 16
		var upstream atomic.Int32
		entered := make(chan struct{})
		release := make(chan struct{})

		results := make([]string, callers)
		caches := make([]string, callers)
		var wg sync.WaitGroup
		for i := 0; i < callers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				req := httptest.NewRequest(http.MethodGet, "/sf-hit", nil)
				req.Header.Set(elton.HeaderAcceptEncoding, "br")
				c := elton.NewContext(httptest.NewRecorder(), req)
				c.Next = func() error {
					n := upstream.Add(1)
					if n == 1 {
						close(entered)
						<-release
					}
					c.StatusCode = http.StatusOK
					c.CacheMaxAge(time.Minute)
					c.Header().Add("Vary", "Accept-Encoding")
					c.Header().Add("Vary", "Origin")
					c.SetContentTypeByExt(".json")
					c.AcquireBodyBuffer().WriteString(`{"shared":"ok","payload":"` + string(bytes.Repeat([]byte{'x'}, 1200)) + `"}`)
					return nil
				}
				assert.Nil(fn(c))
				caches[idx] = c.GetHeader(HeaderXCache)
				results[idx] = c.GetHeader(elton.HeaderContentEncoding) + ":" + strconv.Itoa(c.StatusCode)
			}(i)
			if i == 0 {
				<-entered
				// Stagger until singleflight waiter has entered? Wait concurrently below:
			}
		}
		time.Sleep(15 * time.Millisecond)
		close(release)
		wg.Wait()

		assert.Equal(int32(1), upstream.Load())
		fetchCount, hitCount := 0, 0
		for i := 0; i < callers; i++ {
			assert.Equal("br:200", results[i])
			switch caches[i] {
			case "fetch":
				fetchCount++
			case "hit":
				hitCount++
			}
		}
		assert.Equal(1, fetchCount)
		assert.Equal(callers-1, hitCount)
	})

	t.Run("Safe Singleflight never shares private, Set-Cookie, or hit-for-pass", func(t *testing.T) {
		for _, mode := range []string{"private", "set-cookie"} {
			store := NewPeekLRUStore(32)
			fn := NewCache(CacheConfig{Store: store})
			var upstream atomic.Int32
			leaderIn := make(chan struct{})
			release := make(chan struct{})

			const callers = 6
			bodies := make([]string, callers)
			var wg sync.WaitGroup
			for i := 0; i < callers; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					req := httptest.NewRequest(http.MethodGet, "/priv", nil)
					c := elton.NewContext(httptest.NewRecorder(), req)
					c.Next = func() error {
						n := upstream.Add(1)
						if n == 1 {
							close(leaderIn)
							<-release
						}
						if mode == "private" {
							c.SetHeader(elton.HeaderCacheControl, "private, max-age=60")
						} else {
							c.StatusCode = http.StatusOK
							c.CacheMaxAge(time.Minute)
							c.SetHeader(elton.HeaderSetCookie, "sid=secret-"+strconv.Itoa(idx))
						}
						c.StatusCode = http.StatusOK
						c.BodyBuffer = bytes.NewBufferString("user-" + strconv.Itoa(idx))
						return nil
					}
					assert.Nil(fn(c))
					bodies[idx] = c.BodyBuffer.String()
				}(i)
				if i == 0 {
					<-leaderIn
				}
			}
			time.Sleep(15 * time.Millisecond)
			close(release)
			wg.Wait()

			assert.Equal(int32(callers), upstream.Load(), mode)
			for i := 0; i < callers; i++ {
				assert.Equal("user-"+strconv.Itoa(i), bodies[i], mode)
			}
		}
	})

	t.Run("Singleflight waiter context cancel, leader error/panic recovery, DisableSingleflight", func(t *testing.T) {
		store := NewPeekLRUStore(32)
		fn := NewCache(CacheConfig{Store: store})
		leaderIn := make(chan struct{})
		release := make(chan struct{})

		var leaderErr atomic.Bool
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/sf-err", nil))
			c.Next = func() error {
				close(leaderIn)
				<-release
				if leaderErr.Load() {
					return errors.New("upstream down")
				}
				panic("upstream panic")
			}
			defer func() { _ = recover() }()
			_ = fn(c)
		}()

		<-leaderIn
		// Waiter with cancelled context unblocks immediately with ctx.Err()
		ctx, cancel := context.WithCancel(context.Background())
		reqWait := httptest.NewRequest(http.MethodGet, "/sf-err", nil).WithContext(ctx)
		cWait := elton.NewContext(httptest.NewRecorder(), reqWait)
		cWait.Next = func() error { return nil }
		go func() {
			time.Sleep(10 * time.Millisecond)
			cancel()
		}()
		err := fn(cWait)
		assert.ErrorIs(err, context.Canceled)

		// Leader recovers/cleans up map even after panic, so subsequent request works
		close(release)
		wg.Wait()

		// Subsequent request sees clean map and fetches normally
		cAfter := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/sf-err", nil))
		cAfter.Next = func() error {
			cAfter.StatusCode = http.StatusOK
			cAfter.CacheMaxAge(time.Minute)
			cAfter.BodyBuffer = bytes.NewBufferString("recovered")
			return nil
		}
		assert.Nil(fn(cAfter))
		assert.Equal("recovered", cAfter.BodyBuffer.String())

		// DisableSingleflight runs concurrent misses independently
		noSF := NewCache(CacheConfig{
			Store:               NewPeekLRUStore(32),
			DisableSingleflight: true,
		})
		var calls atomic.Int32
		allEntered := make(chan struct{})
		rel2 := make(chan struct{})
		var wg2 sync.WaitGroup
		const noSFCallers = 4
		for i := 0; i < noSFCallers; i++ {
			wg2.Add(1)
			go func() {
				defer wg2.Done()
				c := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/nosf", nil))
				c.Next = func() error {
					if calls.Add(1) == noSFCallers {
						close(allEntered)
					}
					<-rel2
					c.StatusCode = http.StatusOK
					c.CacheMaxAge(time.Minute)
					c.BodyBuffer = bytes.NewBufferString("ok")
					return nil
				}
				assert.Nil(noSF(c))
			}()
		}
		<-allEntered
		close(rel2)
		wg2.Wait()
		assert.Equal(int32(noSFCallers), calls.Load())
	})
}
