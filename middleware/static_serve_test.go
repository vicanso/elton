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
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
)

const (
	staticPath = "/local"
)

type MockStaticFile struct {
}
type MockFileStat struct{}

func (m *MockStaticFile) Exists(file string) bool {
	return !strings.HasSuffix(file, "notfound.html")
}

func (m *MockStaticFile) Get(file string) ([]byte, error) {
	if file == staticPath+"/error" {
		return nil, errors.New("abcd")
	}
	if file == staticPath+"/index.html" {
		return []byte("<html>xxx</html>"), nil
	}
	if file == staticPath+"/banner.jpg" {
		return []byte("image data"), nil
	}
	return []byte("abcd"), nil
}

func (m *MockStaticFile) Stat(file string) os.FileInfo {
	return &MockFileStat{}
}

func (m *MockStaticFile) NewReader(file string) (io.ReadCloser, error) {
	buf, err := m.Get(file)
	if err != nil {
		return nil, err
	}

	return io.NopCloser(bytes.NewReader(buf)), nil
}

func (mf *MockFileStat) Name() string {
	return "file"
}

func (mf *MockFileStat) Size() int64 {
	return 1024
}

func (mf *MockFileStat) Mode() os.FileMode {
	return os.ModeAppend
}

func (mf *MockFileStat) ModTime() time.Time {
	t, _ := time.Parse(time.RFC3339, "2019-06-08T02:17:54Z")
	return t
}

func (mf *MockFileStat) IsDir() bool {
	return false
}

func (mf *MockFileStat) Sys() any {
	return nil
}

func TestGenerateETag(t *testing.T) {
	assert := assert.New(t)
	assert.Equal(`"0-2jmj7l5rSw0yVb_vlWAYkK_YBwk="`, genETag([]byte("")))
	assert.Equal(`"3-qZk-NkcGgWq6PiVxeFDCbJzQ2J0="`, genETag([]byte("abc")))
}

func TestFSOutOfPath(t *testing.T) {
	assert := assert.New(t)
	fs := FS{}

	assert.Nil(fs.Stat("/b"), "out of path should return nil stat")
	assert.False(fs.Exists("/b"), "file should be not exists")
}
func TestFS(t *testing.T) {
	assert := assert.New(t)
	file := os.Args[0]
	fs := FS{}
	assert.NotNil(NewFSStaticServe(StaticServeConfig{}))
	assert.True(fs.Exists(file), "file should be exists")

	fileInfo := fs.Stat(file)
	assert.NotNil(fileInfo, "stat of file shouldn't be nil")

	buf, err := fs.Get(file)
	assert.Nil(err)
	assert.NotEmpty(buf)

	r, err := fs.NewReader(file)
	assert.Nil(err)
	assert.NotNil(r)
	_ = r.Close()
}

func TestStaticServe(t *testing.T) {
	assert := assert.New(t)
	defaultStatic := NewStaticServe(&MockStaticFile{}, StaticServeConfig{
		Path:             staticPath,
		EnableStrongETag: true,
		DenyQueryString:  true,
		DenyDot:          true,
		Header: map[string]string{
			"X-IDC": "GZ",
		},
		MaxAge:    24 * time.Hour,
		SMaxAge:   5 * time.Minute,
		Immutable: true,
	})

	tests := []struct {
		newContext   func() *elton.Context
		err          error
		eTag         string
		contentType  string
		idc          string
		cacheControl string
	}{
		// deny query string
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/index.html?a=1", nil)
				c := elton.NewContext(httptest.NewRecorder(), req)
				return c
			},
			err: ErrStaticServeNotAllowQueryString,
		},
		// not allow dot file
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/.index.html", nil)
				c := elton.NewContext(httptest.NewRecorder(), req)
				return c
			},
			err: ErrStaticServeNotAllowAccessDot,
		},
		// not found
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/notfound.html", nil)
				c := elton.NewContext(httptest.NewRecorder(), req)
				c.Next = func() error {
					return nil
				}
				return c
			},
			err: ErrStaticServeNotFound,
		},
		// out of path
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/index.html", nil)
				req.URL.Path = "../../index.html"
				res := httptest.NewRecorder()
				c := elton.NewContext(res, req)
				c.Next = func() error {
					return nil
				}
				return c
			},
			err: ErrStaticServeOutOfPath,
		},
		// get file fail
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/error", nil)
				res := httptest.NewRecorder()
				c := elton.NewContext(res, req)
				c.Next = func() error {
					return nil
				}
				return c
			},
			err: errors.New("statusCode=500, category=elton-static-serve, message=abcd, exception=true"),
		},
		// image
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/banner.jpg", nil)
				res := httptest.NewRecorder()
				c := elton.NewContext(res, req)
				c.Next = func() error {
					return nil
				}
				return c
			},
			eTag:         `"a-1oFGwuX-Q3qfLHqK_7iCcc_0YYI="`,
			contentType:  "image/jpeg",
			idc:          "GZ",
			cacheControl: "public, max-age=86400, s-maxage=300, immutable",
		},
		// index html
		{
			newContext: func() *elton.Context {
				req := httptest.NewRequest("GET", "/index.html", nil)
				res := httptest.NewRecorder()
				c := elton.NewContext(res, req)
				c.Next = func() error {
					return nil
				}
				return c
			},
			eTag:         `"10-FKjW3bSjaJvr_QYzQcHNFRn-rxc="`,
			contentType:  "text/html; charset=utf-8",
			idc:          "GZ",
			cacheControl: "public, max-age=86400, s-maxage=300, immutable",
		},
	}
	for _, tt := range tests {
		c := tt.newContext()
		err := defaultStatic(c)
		if err != nil || tt.err != nil {
			assert.Equal(tt.err.Error(), err.Error())
		}
		assert.Equal(tt.eTag, c.GetHeader(elton.HeaderETag))
		assert.Equal(tt.contentType, c.GetHeader(elton.HeaderContentType))
		assert.Equal(tt.idc, c.GetHeader("X-IDC"))
		assert.Equal(tt.cacheControl, c.GetHeader(elton.HeaderCacheControl))
	}
}

type nonSeekStaticFile struct {
	data []byte
	mod  time.Time
}

type nonSeekFileInfo struct {
	size int64
	mod  time.Time
}

func (fi nonSeekFileInfo) Name() string       { return "stream.txt" }
func (fi nonSeekFileInfo) Size() int64        { return fi.size }
func (fi nonSeekFileInfo) Mode() os.FileMode  { return 0o644 }
func (fi nonSeekFileInfo) ModTime() time.Time { return fi.mod }
func (fi nonSeekFileInfo) IsDir() bool        { return false }
func (fi nonSeekFileInfo) Sys() any           { return nil }

func (f *nonSeekStaticFile) Exists(_ string) bool         { return true }
func (f *nonSeekStaticFile) Get(_ string) ([]byte, error) { return f.data, nil }
func (f *nonSeekStaticFile) Stat(_ string) os.FileInfo {
	return nonSeekFileInfo{size: int64(len(f.data)), mod: f.mod}
}
func (f *nonSeekStaticFile) NewReader(_ string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(string(f.data))), nil
}

func TestStaticServeByteRangeAndEdges(t *testing.T) {
	assert := assert.New(t)

	t.Run("parseByteRange unit cases", func(t *testing.T) {
		assert.Equal("bytes 0-3/10", formatContentRange(0, 3, 10))
		assert.Equal(`W/"a-f"`, formatWeakFileETag(10, 15))

		// Valid ranges on size 10
		s, e, ok, unsat, ign := parseByteRange("bytes=0-3", 10)
		assert.True(ok && !unsat && !ign)
		assert.Equal(int64(0), s)
		assert.Equal(int64(3), e)

		s, e, ok, unsat, ign = parseByteRange("bytes=6-", 10)
		assert.True(ok && !unsat && !ign)
		assert.Equal(int64(6), s)
		assert.Equal(int64(9), e)

		s, e, ok, unsat, ign = parseByteRange("bytes=-4", 10)
		assert.True(ok && !unsat && !ign)
		assert.Equal(int64(6), s)
		assert.Equal(int64(9), e)

		// Suffix larger than total clamps to 0..total-1
		s, e, ok, unsat, ign = parseByteRange("bytes=-100", 10)
		assert.True(ok && !unsat && !ign)
		assert.Equal(int64(0), s)
		assert.Equal(int64(9), e)

		// End clamped to total-1
		s, e, ok, unsat, ign = parseByteRange("bytes=5-999", 10)
		assert.True(ok && !unsat && !ign)
		assert.Equal(int64(5), s)
		assert.Equal(int64(9), e)

		// Unsatisfiable cases
		for _, r := range []string{"bytes=-0", "bytes=10-", "bytes=10-12"} {
			_, _, ok, unsat, ign := parseByteRange(r, 10)
			assert.False(ok, r)
			assert.True(unsat, r)
			assert.False(ign, r)
		}
		_, _, _, unsat, _ = parseByteRange("bytes=0-0", 0)
		assert.True(unsat)

		// Ignored / malformed / multi-range cases
		for _, r := range []string{
			"items=0-3",
			"bytes=",
			"bytes=0-1, 2-3",
			"bytes=0",
			"bytes=-",
			"bytes=-abc",
			"bytes=abc-1",
			"bytes=2-1",
			"bytes=2-abc",
		} {
			_, _, ok, unsat, ign := parseByteRange(r, 10)
			assert.False(ok, r)
			assert.False(unsat, r)
			assert.True(ign, r)
		}
	})

	t.Run("Range 206/416/200 over OS file seeker and fileBuf", func(t *testing.T) {
		dir := t.TempDir()
		content := "0123456789"
		assert.Nil(os.WriteFile(filepath.Join(dir, "data.txt"), []byte(content), 0o600))
		subDir := filepath.Join(dir, "docs")
		assert.Nil(os.MkdirAll(subDir, 0o755))
		assert.Nil(os.WriteFile(filepath.Join(subDir, "index.html"), []byte("<h1>idx</h1>"), 0o600))

		el := elton.NewWithoutServer()
		el.Use(NewError(ErrorConfig{ResponseType: "json"}))
		el.GET("/files/{path...}", NewFSStaticServe(StaticServeConfig{
			Path:      dir,
			IndexFile: "index.html",
		}))

		// Partial 0-3 over *os.File seeker
		req := httptest.NewRequest(http.MethodGet, "/files/data.txt", nil)
		req.Header.Set("Range", "bytes=0-3")
		resp := httptest.NewRecorder()
		el.ServeHTTP(resp, req)
		assert.Equal(http.StatusPartialContent, resp.Code)
		assert.Equal("bytes 0-3/10", resp.Header().Get("Content-Range"))
		assert.Equal("bytes", resp.Header().Get("Accept-Ranges"))
		assert.Equal("0123", resp.Body.String())

		// 416 Range Not Satisfiable
		req416 := httptest.NewRequest(http.MethodGet, "/files/data.txt", nil)
		req416.Header.Set("Range", "bytes=50-")
		resp416 := httptest.NewRecorder()
		el.ServeHTTP(resp416, req416)
		assert.Equal(http.StatusRequestedRangeNotSatisfiable, resp416.Code)
		assert.Equal("bytes */10", resp416.Header().Get("Content-Range"))

		// Multi-range falls back to 200 full body
		reqMulti := httptest.NewRequest(http.MethodGet, "/files/data.txt", nil)
		reqMulti.Header.Set("Range", "bytes=0-1, 4-5")
		respMulti := httptest.NewRecorder()
		el.ServeHTTP(respMulti, reqMulti)
		assert.Equal(http.StatusOK, respMulti.Code)
		assert.Equal(content, respMulti.Body.String())

		// Directory resolves IndexFile
		respIdx := httptest.NewRecorder()
		el.ServeHTTP(respIdx, httptest.NewRequest(http.MethodGet, "/files/docs", nil))
		assert.Equal(http.StatusOK, respIdx.Code)
		assert.Equal("<h1>idx</h1>", respIdx.Body.String())

		// StrongETag (fileBuf) + BeforeResponse + NoCacheRegexp + Range 206
		bufStatic := NewFSStaticServe(StaticServeConfig{
			Path:             dir,
			EnableStrongETag: true,
			NoCacheRegexp:    regexp.MustCompile(`data\.txt$`),
			MaxAge:           time.Minute,
			BeforeResponse: func(_ string, b []byte) ([]byte, error) {
				return append([]byte("PRE:"), b...), nil
			},
		})
		el2 := elton.NewWithoutServer()
		el2.GET("/buf/{path...}", bufStatic)
		reqBuf := httptest.NewRequest(http.MethodGet, "/buf/data.txt", nil)
		reqBuf.Header.Set("Range", "bytes=4-7")
		respBuf := httptest.NewRecorder()
		el2.ServeHTTP(respBuf, reqBuf)
		assert.Equal(http.StatusPartialContent, respBuf.Code)
		assert.Equal("bytes 4-7/14", respBuf.Header().Get("Content-Range"))
		assert.Equal("no-cache", respBuf.Header().Get(elton.HeaderCacheControl))
		assert.Equal("0123", respBuf.Body.String())

		// Weak ETag path check (without StrongETag)
		assert.NotEmpty(resp.Header().Get(elton.HeaderETag))
		assert.True(strings.HasPrefix(resp.Header().Get(elton.HeaderETag), "W/\""))
	})

	t.Run("Non-seekable reader, NotFoundNext, nil fs, and BeforeResponse error", func(t *testing.T) {
		nsf := &nonSeekStaticFile{data: []byte("nonseek-body"), mod: time.Unix(1700000000, 0)}
		el := elton.NewWithoutServer()
		el.GET("/ns", NewStaticServe(nsf, StaticServeConfig{}))
		req := httptest.NewRequest(http.MethodGet, "/ns", nil)
		req.Header.Set("Range", "bytes=0-3")
		resp := httptest.NewRecorder()
		el.ServeHTTP(resp, req)
		assert.Equal(http.StatusOK, resp.Code)
		assert.Equal("nonseek-body", resp.Body.String())

		// Nil selector fs returns ErrStaticServeFsIsNil
		fnNilFS := NewEncodingStaticServe(StaticServeConfig{}, func(_ *elton.Context) (string, StaticFile) {
			return "", nil
		})
		cNil := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		assert.Equal(ErrStaticServeFsIsNil, fnNilFS(cNil))

		// NotFoundNext passes to Next
		fnNext := NewFSStaticServe(StaticServeConfig{
			Path:         t.TempDir(),
			NotFoundNext: true,
		})
		called := false
		cNF := elton.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/absent.js", nil))
		cNF.Next = func() error { called = true; return nil }
		assert.Nil(fnNext(cNF))
		assert.True(called)
	})

	t.Run("SPA FallbackFile and RFC 9110 If-Range", func(t *testing.T) {
		dir := t.TempDir()
		assert.Nil(os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>spa</html>"), 0o600))
		assert.Nil(os.WriteFile(filepath.Join(dir, "app.js"), []byte("console.log('app')"), 0o600))
		assert.Nil(os.WriteFile(filepath.Join(dir, "data.bin"), []byte("0123456789"), 0o600))

		// FallbackFile escaping basePath panics at construction
		assert.Panics(func() {
			NewFSStaticServe(StaticServeConfig{
				Path:         dir,
				FallbackFile: "../secret.html",
			})
		})
		assert.Panics(func() {
			NewFSStaticServe(StaticServeConfig{
				Path:         "",
				FallbackFile: "../secret.html",
			})
		})

		// SPA FallbackFile serves index.html on missing routes, serves asset on existing routes
		eSPA := elton.NewWithoutServer()
		eSPA.GET("/{path...}", NewFSStaticServe(StaticServeConfig{
			Path:         dir,
			FallbackFile: "index.html",
		}))

		rRoute := httptest.NewRecorder()
		eSPA.ServeHTTP(rRoute, httptest.NewRequest(http.MethodGet, "/users/profile/42", nil))
		assert.Equal(http.StatusOK, rRoute.Code)
		assert.Equal("<html>spa</html>", rRoute.Body.String())
		assert.Equal("text/html; charset=utf-8", rRoute.Header().Get(elton.HeaderContentType))

		rAsset := httptest.NewRecorder()
		eSPA.ServeHTTP(rAsset, httptest.NewRequest(http.MethodGet, "/app.js", nil))
		assert.Equal(http.StatusOK, rAsset.Code)
		assert.Equal("console.log('app')", rAsset.Body.String())

		// Missing FallbackFile still falls through to ErrStaticServeNotFound / 404
		eMissingFB := elton.NewWithoutServer()
		eMissingFB.Use(NewError(ErrorConfig{ResponseType: "json"}))
		eMissingFB.GET("/{path...}", NewFSStaticServe(StaticServeConfig{
			Path:         dir,
			FallbackFile: "absent.html",
		}))
		rMissingFB := httptest.NewRecorder()
		eMissingFB.ServeHTTP(rMissingFB, httptest.NewRequest(http.MethodGet, "/unknown", nil))
		assert.Equal(http.StatusNotFound, rMissingFB.Code)

		// RFC 9110 If-Range with Strong ETag and Last-Modified
		eRange := elton.NewWithoutServer()
		eRange.GET("/files/{path...}", NewFSStaticServe(StaticServeConfig{
			Path:             dir,
			EnableStrongETag: true,
		}))
		fullResp := httptest.NewRecorder()
		eRange.ServeHTTP(fullResp, httptest.NewRequest(http.MethodGet, "/files/data.bin", nil))
		strongETag := fullResp.Header().Get(elton.HeaderETag)
		lastMod := fullResp.Header().Get(elton.HeaderLastModified)
		assert.NotEmpty(strongETag)
		assert.NotEmpty(lastMod)

		// Matching strong ETag -> 206 Partial Content
		reqMatchETag := httptest.NewRequest(http.MethodGet, "/files/data.bin", nil)
		reqMatchETag.Header.Set("Range", "bytes=0-3")
		reqMatchETag.Header.Set("If-Range", strongETag)
		respMatchETag := httptest.NewRecorder()
		eRange.ServeHTTP(respMatchETag, reqMatchETag)
		assert.Equal(http.StatusPartialContent, respMatchETag.Code)
		assert.Equal("0123", respMatchETag.Body.String())

		// Mismatched ETag -> 200 full body
		reqMismatchETag := httptest.NewRequest(http.MethodGet, "/files/data.bin", nil)
		reqMismatchETag.Header.Set("Range", "bytes=0-3")
		reqMismatchETag.Header.Set("If-Range", `"wrong-etag"`)
		respMismatchETag := httptest.NewRecorder()
		eRange.ServeHTTP(respMismatchETag, reqMismatchETag)
		assert.Equal(http.StatusOK, respMismatchETag.Code)
		assert.Equal("0123456789", respMismatchETag.Body.String())

		// Weak ETag in If-Range -> 200 full body per RFC 9110 §13.1.5
		reqWeakETag := httptest.NewRequest(http.MethodGet, "/files/data.bin", nil)
		reqWeakETag.Header.Set("Range", "bytes=0-3")
		reqWeakETag.Header.Set("If-Range", "W/"+strongETag)
		respWeakETag := httptest.NewRecorder()
		eRange.ServeHTTP(respWeakETag, reqWeakETag)
		assert.Equal(http.StatusOK, respWeakETag.Code)

		// Matching Last-Modified HTTP-date -> 206 Partial Content
		reqMatchDate := httptest.NewRequest(http.MethodGet, "/files/data.bin", nil)
		reqMatchDate.Header.Set("Range", "bytes=2-5")
		reqMatchDate.Header.Set("If-Range", lastMod)
		respMatchDate := httptest.NewRecorder()
		eRange.ServeHTTP(respMatchDate, reqMatchDate)
		assert.Equal(http.StatusPartialContent, respMatchDate.Code)
		assert.Equal("2345", respMatchDate.Body.String())

		// Stale Last-Modified / invalid date -> 200 full body
		for _, ir := range []string{"Wed, 21 Oct 2015 07:28:00 GMT", "not-a-date"} {
			reqStale := httptest.NewRequest(http.MethodGet, "/files/data.bin", nil)
			reqStale.Header.Set("Range", "bytes=0-3")
			reqStale.Header.Set("If-Range", ir)
			respStale := httptest.NewRecorder()
			eRange.ServeHTTP(respStale, reqStale)
			assert.Equal(http.StatusOK, respStale.Code, ir)
		}

		// Unit checks for matchIfRange(nil fileInfo) and isWithinBasePath
		assert.False(matchIfRange(lastMod, "", nil))
		assert.True(isWithinBasePath(".", "index.html"))
		assert.False(isWithinBasePath(".", "/etc/passwd"))
	})
}
