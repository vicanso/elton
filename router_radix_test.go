// MIT License

// Copyright (c) 2026 Tree Xie

package elton

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

func writeTestText(c *Context, code int, s string) error {
	c.StatusCode = code
	c.BodyBuffer = bytes.NewBufferString(s)
	return nil
}

func TestRadixRouterMatchingAndPrecedence(t *testing.T) {
	assert := assert.New(t)
	e := NewWithoutServer()

	e.GET("/", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "root")
	})
	e.GET("/dir/{$}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "exact-dir")
	})
	e.GET("/users/profile/{tab}/edit", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "profile-edit:"+c.Param("tab"))
	})
	e.GET("/users/{id}/settings", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "settings:"+c.Param("id"))
	})
	e.GET("/users/{id}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "user:"+c.Param("id"))
	})
	e.GET("/files/{path...}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "files:"+c.Param("path"))
	})
	e.GET("/a/{path...}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "a:"+c.Param("path"))
	})
	e.GET("/ab/{id}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "ab:"+c.Param("id"))
	})
	e.GET("/nested/{id}/files/{path...}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, c.Param("id")+":"+c.Param("path"))
	})
	e.HEAD("/explicit-head", func(c *Context) error {
		c.SetHeader("X-Explicit-Head", "1")
		c.StatusCode = http.StatusNoContent
		return nil
	})
	e.Handle("", "/any-method", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "any:"+c.Request.Method)
	})
	e.Handle("PROPFIND", "/dav/{item}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "dav:"+c.Param("item"))
	})

	cases := []struct {
		method   string
		target   string
		code     int
		body     string
		location string
		allow    string
	}{
		{http.MethodGet, "/", http.StatusOK, "root", "", ""},
		{http.MethodHead, "/", http.StatusOK, "root", "", ""},
		{http.MethodGet, "/dir/", http.StatusOK, "exact-dir", "", ""},
		{http.MethodGet, "/dir", http.StatusNotFound, "Not Found", "", ""},
		// Static prefix vs param backtracking
		{http.MethodGet, "/users/profile/bio/edit", http.StatusOK, "profile-edit:bio", "", ""},
		{http.MethodGet, "/users/profile/settings", http.StatusOK, "settings:profile", "", ""},
		{http.MethodGet, "/users/42", http.StatusOK, "user:42", "", ""},
		// Empty segment must not match {id}
		{http.MethodGet, "/users/", http.StatusNotFound, "Not Found", "", ""},
		{http.MethodGet, "/users//settings", http.StatusNotFound, "Not Found", "", ""},
		// Catch-all + empty tail
		{http.MethodGet, "/files/img/logo.png", http.StatusOK, "files:img/logo.png", "", ""},
		{http.MethodGet, "/files/", http.StatusOK, "files:", "", ""},
		// Trailing-slash redirects on catch-all
		{http.MethodGet, "/files?v=1", http.StatusMovedPermanently, "", "/files/?v=1", ""},
		{http.MethodHead, "/files", http.StatusMovedPermanently, "", "/files/", ""},
		{http.MethodGet, "/a", http.StatusMovedPermanently, "", "/a/", ""},
		{http.MethodGet, "/ab/99", http.StatusOK, "ab:99", "", ""},
		{http.MethodGet, "/nested/u1/files", http.StatusMovedPermanently, "", "/nested/u1/files/", ""},
		{http.MethodGet, "/nested/u1/files/doc.pdf", http.StatusOK, "u1:doc.pdf", "", ""},
		// Explicit HEAD & method-agnostic
		{http.MethodHead, "/explicit-head", http.StatusNoContent, "", "", ""},
		{http.MethodPut, "/any-method", http.StatusOK, "any:PUT", "", ""},
		// Custom method & 405 Allow
		{"PROPFIND", "/dav/folder", http.StatusOK, "dav:folder", "", ""},
		{http.MethodDelete, "/dav/folder", http.StatusMethodNotAllowed, "Method Not Allowed", "", "PROPFIND"},
		{http.MethodPost, "/users/42", http.StatusMethodNotAllowed, "Method Not Allowed", "", "GET, HEAD"},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.target, nil)
		resp := httptest.NewRecorder()
		e.ServeHTTP(resp, req)
		assert.Equal(tc.code, resp.Code, tc.method+" "+tc.target)
		if tc.body != "" {
			assert.Equal(tc.body, resp.Body.String(), tc.method+" "+tc.target)
		}
		if tc.location != "" {
			assert.Equal(tc.location, resp.Header().Get(HeaderLocation), tc.method+" "+tc.target)
		}
		if tc.allow != "" {
			assert.Equal(tc.allow, resp.Header().Get("Allow"), tc.method+" "+tc.target)
		}
	}
}

func TestRadixRouterPanics(t *testing.T) {
	assert := assert.New(t)
	badPatterns := []string{
		"no-leading-slash",
		"/unexpected}",
		"/a-{id}",
		"/{id}-b",
		"/users/{id",
		"/{$}/extra",
		"/files/{path...}/more",
		"/users/{id:[0-9]+}",
		"/users/{}",
		"/files/{...}",
		"/users/{id}/posts/{id}",
	}
	for _, pat := range badPatterns {
		e := NewWithoutServer()
		assert.Panics(func() {
			e.GET(pat, func(c *Context) error { return nil })
		}, pat)
	}

	// Duplicate static
	e := NewWithoutServer()
	e.GET("/dup", func(c *Context) error { return nil })
	assert.Panics(func() {
		e.GET("/dup", func(c *Context) error { return nil })
	})

	// Duplicate dynamic
	e.GET("/items/{id}", func(c *Context) error { return nil })
	assert.Panics(func() {
		e.GET("/items/{other}", func(c *Context) error { return nil })
	})
}

func TestRadixRouterConcurrentAccess(t *testing.T) {
	assert := assert.New(t)
	e := NewWithoutServer()
	e.GET("/items/{id}", func(c *Context) error {
		c.BodyBuffer = bytes.NewBufferString(c.Param("id"))
		return nil
	})

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				req := httptest.NewRequest(http.MethodGet, "/items/abc", nil)
				resp := httptest.NewRecorder()
				e.ServeHTTP(resp, req)
				assert.Equal(http.StatusOK, resp.Code)
				assert.Equal("abc", resp.Body.String())
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkGitHubAPIReal(b *testing.B) {
	e := NewWithoutServer()
	loadRoutes(e, githubAPI)
	paths := []string{
		"/authorizations",
		"/authorizations/123",
		"/repos/vicanso/elton/issues/42/comments",
		"/users/tree/received_events/public",
		"/teams/7/repos/org/proj",
		"/emojis",
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	resp := httptest.NewRecorder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req.URL.Path = paths[i%len(paths)]
		resp.Body.Reset()
		e.ServeHTTP(resp, req)
	}
}

func TestRadixRouterCustomAndEdgeCases(t *testing.T) {
	assert := assert.New(t)
	e := NewWithoutServer()

	// Multiple routes with the same custom method (static + dynamic + catch-all)
	e.Handle("PROPFIND", "/dav/static", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "dav-static")
	})
	e.Handle("PROPFIND", "/dav/tree/{path...}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "dav-tree:"+c.Param("path"))
	})
	e.Handle("MKCOL", "/dav/static", func(c *Context) error {
		return writeTestText(c, http.StatusCreated, "mkcol")
	})

	// Method-agnostic catch-all route & dynamic exact-end route
	e.Handle("", "/anydir/{path...}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "anydir:"+c.Param("path"))
	})
	e.GET("/items/{id}/{$}", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "exact-item:"+c.Param("id"))
	})

	// Duplicate custom static route must panic
	assert.Panics(func() {
		e.Handle("PROPFIND", "/dav/static", func(c *Context) error { return nil })
	})

	// Custom static hit
	resp := httptest.NewRecorder()
	e.ServeHTTP(resp, httptest.NewRequest("PROPFIND", "/dav/static", nil))
	assert.Equal(http.StatusOK, resp.Code)
	assert.Equal("dav-static", resp.Body.String())

	// Custom dynamic miss -> 404
	resp = httptest.NewRecorder()
	e.ServeHTTP(resp, httptest.NewRequest("PROPFIND", "/dav/nope", nil))
	assert.Equal(http.StatusNotFound, resp.Code)

	// Custom method catch-all trailing slash redirect
	resp = httptest.NewRecorder()
	e.ServeHTTP(resp, httptest.NewRequest("PROPFIND", "/dav/tree", nil))
	assert.Equal(http.StatusMovedPermanently, resp.Code)
	assert.Equal("/dav/tree/", resp.Header().Get(HeaderLocation))

	// Method-agnostic catch-all trailing slash redirect
	resp = httptest.NewRecorder()
	e.ServeHTTP(resp, httptest.NewRequest(http.MethodDelete, "/anydir", nil))
	assert.Equal(http.StatusMovedPermanently, resp.Code)
	assert.Equal("/anydir/", resp.Header().Get(HeaderLocation))

	// 405 listing custom methods in Allow
	resp = httptest.NewRecorder()
	e.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/dav/static", nil))
	assert.Equal(http.StatusMethodNotAllowed, resp.Code)
	assert.Equal("PROPFIND, MKCOL", resp.Header().Get("Allow"))

	// Dynamic {$} matches trailing slash only
	resp = httptest.NewRecorder()
	e.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/items/7/", nil))
	assert.Equal(http.StatusOK, resp.Code)
	assert.Equal("exact-item:7", resp.Body.String())
	resp = httptest.NewRecorder()
	e.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/items/7", nil))
	assert.Equal(http.StatusNotFound, resp.Code)

	// Empty path lookup normalizes to "/"
	e.GET("/", func(c *Context) error {
		return writeTestText(c, http.StatusOK, "root")
	})
	entry, _, _ := e.router.lookup(http.MethodGet, "", new(RouteParams))
	assert.NotNil(entry)
}
