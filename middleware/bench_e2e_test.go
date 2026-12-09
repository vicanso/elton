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
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vicanso/elton/v2"
)

type benchPayload struct {
	ID      int      `json:"id"`
	Name    string   `json:"name"`
	Tags    []string `json:"tags"`
	Active  bool     `json:"active"`
	Message string   `json:"message"`
}

func makeBenchPayload(repeat int) []byte {
	return []byte(`{"id":42,"name":"elton","tags":["web","go","middleware"],"active":true,"message":"` + strings.Repeat("hello-elton-v2-", repeat) + `"}`)
}

type noopCacheStore struct{}

func (noopCacheStore) Get(_ context.Context, _ string) ([]byte, error) {
	return nil, nil
}

func (noopCacheStore) Set(_ context.Context, _ string, _ []byte, _ time.Duration) error {
	return nil
}

func BenchmarkE2ERecommendedGET(b *testing.B) {
	e := elton.NewWithoutServer()
	e.Use(Recommended()...)
	item := &benchPayload{
		ID:      1,
		Name:    "elton",
		Tags:    []string{"go", "http", "framework"},
		Active:  true,
		Message: "ok",
	}
	e.GET("/items/{id}", func(c *elton.Context) error {
		c.Body = item
		return nil
	})
	req := httptest.NewRequest(http.MethodGet, "/items/123", nil)
	req.Header.Set("Accept", "application/json")
	resp := httptest.NewRecorder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp.Body.Reset()
		clear(resp.Header())
		e.ServeHTTP(resp, req)
	}
}

func BenchmarkE2ERecommendedPOST(b *testing.B) {
	e := elton.NewWithoutServer()
	e.Use(Recommended()...)
	raw := makeBenchPayload(2)
	e.POST("/items", func(c *elton.Context) error {
		c.Body = map[string]any{
			"size": len(c.RequestBody),
			"ok":   true,
		}
		return nil
	})
	br := bytes.NewReader(raw)
	req := httptest.NewRequest(http.MethodPost, "/items", br)
	req.Header.Set(elton.HeaderContentType, "application/json")
	req.Header.Set("Accept", "application/json")
	resp := httptest.NewRecorder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		br.Reset(raw)
		req.Body = io.NopCloser(br)
		req.ContentLength = int64(len(raw))
		resp.Body.Reset()
		clear(resp.Header())
		e.ServeHTTP(resp, req)
	}
}

func BenchmarkE2EFullStackCompressed(b *testing.B) {
	e := elton.NewWithoutServer()
	e.Use(NewLogger(LoggerConfig{
		Format: LoggerTiny,
		OnLog:  func(_ string, _ *elton.Context) {},
	}))
	e.Use(Recommended()...)
	e.Use(NewDefaultCompress())
	item := &benchPayload{
		ID:      99,
		Name:    "elton-full-stack",
		Tags:    []string{"fast", "compact", "pool"},
		Active:  true,
		Message: strings.Repeat("compressible-payload-data-", 160),
	}
	e.GET("/large", func(c *elton.Context) error {
		c.Body = item
		return nil
	})
	req := httptest.NewRequest(http.MethodGet, "/large", nil)
	req.Header.Set(elton.HeaderAcceptEncoding, "gzip")
	req.Header.Set("Accept", "application/json")
	resp := httptest.NewRecorder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp.Body.Reset()
		clear(resp.Header())
		e.ServeHTTP(resp, req)
	}
}

func BenchmarkCompressGzip(b *testing.B) {
	raw := makeBenchPayload(256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf, err := GzipCompress(raw, 0)
		if err != nil {
			b.Fatal(err)
		}
		out, err := GzipDecompress(buf.Bytes())
		if err != nil || out.Len() != len(raw) {
			b.Fatal(err)
		}
	}
}

func BenchmarkCompressBrotli(b *testing.B) {
	raw := makeBenchPayload(256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf, err := BrotliCompress(raw, 4)
		if err != nil {
			b.Fatal(err)
		}
		out, err := BrotliDecompress(buf.Bytes())
		if err != nil || out.Len() != len(raw) {
			b.Fatal(err)
		}
	}
}

func BenchmarkCompressZstd(b *testing.B) {
	raw := makeBenchPayload(256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf, err := ZstdCompress(raw, 3)
		if err != nil {
			b.Fatal(err)
		}
		out, err := ZstdDecompress(buf.Bytes())
		if err != nil || out.Len() != len(raw) {
			b.Fatal(err)
		}
	}
}

func BenchmarkCacheFetch(b *testing.B) {
	raw := makeBenchPayload(128)
	fn := NewDefaultCache(noopCacheStore{})
	req := httptest.NewRequest(http.MethodGet, "/cache-fetch", nil)
	req.Header.Set(elton.HeaderAcceptEncoding, "br")
	resp := httptest.NewRecorder()
	c := elton.NewContext(resp, req)
	c.Next = func() error {
		c.CacheMaxAge(time.Minute)
		c.SetContentTypeByExt(".json")
		c.BodyBuffer = bytes.NewBuffer(raw)
		return nil
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.StatusCode = 0
		c.BodyBuffer = nil
		clear(c.Header())
		if err := fn(c); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCacheHit(b *testing.B) {
	raw := makeBenchPayload(128)
	store := NewPeekLRUStore(128)
	fn := NewDefaultCache(store)
	req := httptest.NewRequest(http.MethodGet, "/cache-hit", nil)
	req.Header.Set(elton.HeaderAcceptEncoding, "br")

	warmCtx := elton.NewContext(httptest.NewRecorder(), req)
	warmCtx.Next = func() error {
		warmCtx.CacheMaxAge(time.Minute)
		warmCtx.SetContentTypeByExt(".json")
		warmCtx.BodyBuffer = bytes.NewBuffer(raw)
		return nil
	}
	if err := fn(warmCtx); err != nil {
		b.Fatal(err)
	}

	c := elton.NewContext(httptest.NewRecorder(), req)
	c.Next = func() error {
		b.Fatal("cache hit should not invoke Next")
		return nil
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.StatusCode = 0
		c.BodyBuffer = nil
		clear(c.Header())
		if err := fn(c); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetCacheMaxAge(b *testing.B) {
	h := http.Header{}
	h.Set(elton.HeaderCacheControl, "public, max-age=300, s-maxage=600")
	h.Set(HeaderAge, "30")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if GetCacheMaxAge(h) != 570 {
			b.Fatal("unexpected max age")
		}
	}
}

func BenchmarkLoggerTiny(b *testing.B) {
	fn := NewLogger(LoggerConfig{
		Format: LoggerTiny,
		OnLog:  func(_ string, _ *elton.Context) {},
	})
	req := httptest.NewRequest(http.MethodGet, "/users/123?tab=profile", nil)
	resp := httptest.NewRecorder()
	c := elton.NewContext(resp, req)
	c.StatusCode = http.StatusOK
	c.BodyBuffer = bytes.NewBufferString(strings.Repeat("x", 2048))
	c.Next = func() error { return nil }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fn(c); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoggerCombined(b *testing.B) {
	fn := NewLogger(LoggerConfig{
		Format: LoggerCombined,
		OnLog:  func(_ string, _ *elton.Context) {},
	})
	req := httptest.NewRequest(http.MethodGet, "/users/123?tab=profile", nil)
	req.Header.Set("Referer", "https://example.com/")
	req.Header.Set("User-Agent", "elton-bench/2.0")
	resp := httptest.NewRecorder()
	c := elton.NewContext(resp, req)
	c.StatusCode = http.StatusOK
	c.BodyBuffer = bytes.NewBufferString(strings.Repeat("x", 2048))
	c.Next = func() error { return nil }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := fn(c); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRequestID(b *testing.B) {
	fn := NewDefaultRequestID()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp := httptest.NewRecorder()
	c := elton.NewContext(resp, req)
	c.Next = func() error { return nil }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Reset()
		c.Request = req
		c.Response = resp
		c.Next = func() error { return nil }
		req.Header.Del(HeaderXRequestID)
		clear(resp.Header())
		if err := fn(c); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkE2ECompressedPipeline(b *testing.B) {
	e := elton.NewWithoutServer()
	e.Use(NewLogger(LoggerConfig{
		Format: LoggerTiny,
		OnLog:  func(_ string, _ *elton.Context) {},
	}))
	e.Use(NewDefaultCompress())
	e.Use(Recommended()...)
	item := &benchPayload{
		ID:      99,
		Name:    "elton-full-stack",
		Tags:    []string{"fast", "compact", "pool"},
		Active:  true,
		Message: strings.Repeat("compressible-payload-data-", 160),
	}
	e.GET("/large", func(c *elton.Context) error {
		c.Body = item
		return nil
	})
	req := httptest.NewRequest(http.MethodGet, "/large", nil)
	req.Header.Set(elton.HeaderAcceptEncoding, "gzip")
	req.Header.Set("Accept", "application/json")
	resp := httptest.NewRecorder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp.Body.Reset()
		clear(resp.Header())
		e.ServeHTTP(resp, req)
	}
}

func BenchmarkE2EStreamJSON(b *testing.B) {
	e := elton.NewWithoutServer()
	e.Use(NewRecover())
	e.Use(NewDefaultError())
	e.Use(NewResponder(ResponderConfig{
		Stream: true,
	}))
	item := &benchPayload{
		ID:      99,
		Name:    "elton-stream",
		Tags:    []string{"go1.27", "jsonv2", "stream"},
		Active:  true,
		Message: strings.Repeat("stream-payload-data-", 160),
	}
	e.GET("/stream", func(c *elton.Context) error {
		c.Body = item
		return nil
	})
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	req.Header.Set("Accept", "application/json")
	resp := httptest.NewRecorder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp.Body.Reset()
		clear(resp.Header())
		e.ServeHTTP(resp, req)
	}
}
