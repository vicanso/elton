// MIT License

// Copyright (c) 2026 Tree Xie

package elton

import (
	"net/http"
	"testing"
)

// FuzzRadixRouterLookup verifies that arbitrary method/path inputs never panic during lookup.
func FuzzRadixRouterLookup(f *testing.F) {
	f.Add(http.MethodGet, "/")
	f.Add(http.MethodGet, "/users/42")
	f.Add(http.MethodGet, "/users/profile/settings")
	f.Add(http.MethodGet, "/files/a/b/c")
	f.Add(http.MethodGet, "/files")
	f.Add(http.MethodPost, "/users/42")
	f.Add(http.MethodGet, "")
	f.Add(http.MethodGet, "///")

	r := newRadixRouter()
	noop := &routeEntry{handlers: []Handler{func(_ *Context) error { return nil }}}
	r.add(http.MethodGet, "/{$}", noop)
	r.add(http.MethodGet, "/users/profile/{tab}/edit", noop)
	r.add(http.MethodGet, "/users/{id}/settings", noop)
	r.add(http.MethodGet, "/users/{id}", noop)
	r.add(http.MethodGet, "/files/{path...}", noop)
	r.add(http.MethodPost, "/items/{id}", noop)

	f.Fuzz(func(t *testing.T, method, path string) {
		var params RouteParams
		_, _, _ = r.lookup(method, path, &params)
	})
}

// FuzzFresh verifies Fresh header parsing never panics on arbitrary date/ETag/Cache-Control inputs.
func FuzzFresh(f *testing.F) {
	f.Add("Sat, 01 Jan 2000 00:00:00 GMT", `"foo"`, "", "Sat, 01 Jan 2000 00:00:00 GMT", `"foo"`)
	f.Add("", `W/"foo", "bar"`, "max-age=0, no-cache", "", `W/"bar"`)
	f.Add("invalid-date", "*", "", "Monday, 02-Jan-06 15:04:05 MST", `"tag"`)

	f.Fuzz(func(t *testing.T, modifiedSince, noneMatch, cacheControl, lastModified, etag string) {
		_ = isFresh(modifiedSince, noneMatch, cacheControl, lastModified, etag)
	})
}
