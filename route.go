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

package elton

import (
	"strings"
)

// normalizeRoutePath converts limited legacy chi-style segments to net/http ServeMux patterns.
//
//   - ":name" at a path segment start → "{name}"
//   - trailing "/*" → "/{path...}" (catch-all; read with Param("path") or Params.Values[0])
//
// Patterns already using ServeMux syntax ({name}, {name...}, {$}) are left unchanged.
// Regexp constraints like {id:[0-9]+} are not supported and will panic at registration.
func normalizeRoutePath(path string) string {
	if path == "" || path == "/" {
		// Bare "/" is a prefix catch-all in ServeMux; elton treats it as exact root.
		return "/{$}"
	}
	if base, ok := strings.CutSuffix(path, "/*"); ok {
		path = base + "/{path...}"
	}
	if !strings.Contains(path, ":") {
		return path
	}
	var b strings.Builder
	b.Grow(len(path) + 4)
	for i := 0; i < len(path); {
		// Convert :name at segment start (after '/' or at beginning).
		if path[i] == ':' && (i == 0 || path[i-1] == '/') {
			j := i + 1
			for j < len(path) && isRouteIdentByte(path[j]) {
				j++
			}
			if j > i+1 {
				b.WriteByte('{')
				b.WriteString(path[i+1 : j])
				b.WriteByte('}')
				i = j
				continue
			}
		}
		b.WriteByte(path[i])
		i++
	}
	return b.String()
}

// extractParamNames returns wildcard names from a ServeMux path pattern, in order.
// {$} and anonymous trailing-slash multis are omitted.
func extractParamNames(path string) []string {
	var names []string
	for i := 0; i < len(path); i++ {
		if path[i] != '{' {
			continue
		}
		end := strings.IndexByte(path[i:], '}')
		if end < 0 {
			break
		}
		name := path[i+1 : i+end]
		i += end
		if name == "" || name == "$" {
			continue
		}
		if n, ok := strings.CutSuffix(name, "..."); ok {
			name = n
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func isRouteIdentByte(c byte) bool {
	return c == '_' ||
		(c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9')
}
