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

package elton

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
)

const (
	methodIdxGET = iota
	methodIdxHEAD
	methodIdxPOST
	methodIdxPUT
	methodIdxPATCH
	methodIdxDELETE
	methodIdxOPTIONS
	methodIdxTRACE
	methodIdxAny
	stdMethodCount
)

var stdMethodNames = [8]string{
	http.MethodGet,
	http.MethodHead,
	http.MethodPost,
	http.MethodPut,
	http.MethodPatch,
	http.MethodDelete,
	http.MethodOptions,
	http.MethodTrace,
}

func methodIndex(method string) int {
	switch method {
	case http.MethodGet:
		return methodIdxGET
	case http.MethodHead:
		return methodIdxHEAD
	case http.MethodPost:
		return methodIdxPOST
	case http.MethodPut:
		return methodIdxPUT
	case http.MethodPatch:
		return methodIdxPATCH
	case http.MethodDelete:
		return methodIdxDELETE
	case http.MethodOptions:
		return methodIdxOPTIONS
	case http.MethodTrace:
		return methodIdxTRACE
	case "":
		return methodIdxAny
	default:
		return -1
	}
}

type routeEntry struct {
	route      string
	handlers   []Handler
	paramNames []string

	// Cached resolved handler names for EnableTrace; refreshed only if funcNameVer changes.
	namesMu      sync.RWMutex
	nameVer      uint64
	handlerNames []string
}

type nodeKind uint8

const (
	nodeStatic nodeKind = iota
	nodeParam
	nodeCatchAll
)

type routeToken struct {
	kind    nodeKind
	literal string
}

type radixNode struct {
	kind          nodeKind
	prefix        string
	indices       string
	children      []*radixNode
	paramChild    *radixNode
	catchAllChild *radixNode
	entry         *routeEntry
}

type radixRouter struct {
	mu           sync.RWMutex
	static       [stdMethodCount]map[string]*routeEntry
	trees        [stdMethodCount]*radixNode
	customStatic map[string]map[string]*routeEntry
	customTrees  map[string]*radixNode
	customList   []string
}

func newRadixRouter() *radixRouter {
	return &radixRouter{}
}

func isValidParamIdent(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !isRouteIdentByte(c) && c != '-' {
			return false
		}
	}
	return true
}

func parseRoutePattern(pattern string) (tokens []routeToken, paramNames []string, staticPath string, isStatic bool) {
	if pattern == "" || pattern[0] != '/' {
		panic(fmt.Sprintf("invalid route pattern %q: must start with '/'", pattern))
	}

	if !strings.ContainsAny(pattern, "{}") {
		return nil, nil, pattern, true
	}

	if prefix, ok := strings.CutSuffix(pattern, "/{$}"); ok && !strings.ContainsAny(prefix, "{}") {
		if prefix == "" {
			return nil, nil, "/", true
		}
		return nil, nil, prefix + "/", true
	}

	seen := make(map[string]struct{}, 4)
	litStart := 0
	for i := 0; i < len(pattern); {
		ch := pattern[i]
		if ch == '}' {
			panic(fmt.Sprintf("invalid route pattern %q: unexpected '}'", pattern))
		}
		if ch != '{' {
			i++
			continue
		}
		if i == 0 || pattern[i-1] != '/' {
			panic(fmt.Sprintf("invalid route pattern %q: wildcard must start a path segment", pattern))
		}
		end := strings.IndexByte(pattern[i+1:], '}')
		if end < 0 {
			panic(fmt.Sprintf("invalid route pattern %q: unclosed '{'", pattern))
		}
		raw := pattern[i+1 : i+1+end]
		after := i + 1 + end + 1
		if after < len(pattern) && pattern[after] != '/' {
			panic(fmt.Sprintf("invalid route pattern %q: wildcard must occupy full path segment", pattern))
		}

		if lit := pattern[litStart:i]; lit != "" {
			tokens = append(tokens, routeToken{kind: nodeStatic, literal: lit})
		}

		if raw == "$" {
			if after != len(pattern) {
				panic(fmt.Sprintf("invalid route pattern %q: {$} must be at the end", pattern))
			}
			litStart = after
			i = after
			continue
		}

		if name, ok := strings.CutSuffix(raw, "..."); ok {
			if after != len(pattern) {
				panic(fmt.Sprintf("invalid route pattern %q: catch-all wildcard must be at the end", pattern))
			}
			if !isValidParamIdent(name) {
				panic(fmt.Sprintf("invalid route pattern %q: invalid wildcard name %q", pattern, raw))
			}
			if _, exists := seen[name]; exists {
				panic(fmt.Sprintf("invalid route pattern %q: duplicate wildcard %q", pattern, name))
			}
			seen[name] = struct{}{}
			paramNames = append(paramNames, name)
			tokens = append(tokens, routeToken{kind: nodeCatchAll})
			litStart = after
			i = after
			continue
		}

		if !isValidParamIdent(raw) {
			panic(fmt.Sprintf("invalid route pattern %q: invalid wildcard name %q", pattern, raw))
		}
		if _, exists := seen[raw]; exists {
			panic(fmt.Sprintf("invalid route pattern %q: duplicate wildcard %q", pattern, raw))
		}
		seen[raw] = struct{}{}
		paramNames = append(paramNames, raw)
		tokens = append(tokens, routeToken{kind: nodeParam})
		litStart = after
		i = after
	}

	if lit := pattern[litStart:]; lit != "" {
		tokens = append(tokens, routeToken{kind: nodeStatic, literal: lit})
	}
	if len(paramNames) == 0 {
		// e.g. /dir/{$} that wasn't caught above
		var b strings.Builder
		for _, tok := range tokens {
			b.WriteString(tok.literal)
		}
		return nil, nil, b.String(), true
	}
	return tokens, paramNames, "", false
}

func commonPrefixLen(a, b string) int {
	n := min(len(a), len(b))
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

func (n *radixNode) getStaticChild(b byte) (int, *radixNode) {
	for i := 0; i < len(n.indices); i++ {
		if n.indices[i] == b {
			return i, n.children[i]
		}
	}
	return -1, nil
}

func (n *radixNode) addStaticChild(child *radixNode) {
	n.indices += string(child.prefix[0])
	n.children = append(n.children, child)
}

func (n *radixNode) insertStatic(lit string) *radixNode {
	cur := n
	for lit != "" {
		idx, child := cur.getStaticChild(lit[0])
		if child == nil {
			child = &radixNode{
				kind:   nodeStatic,
				prefix: lit,
			}
			cur.addStaticChild(child)
			return child
		}
		lcp := commonPrefixLen(child.prefix, lit)
		if lcp == len(child.prefix) {
			cur = child
			lit = lit[lcp:]
			continue
		}
		// Split child at lcp.
		split := &radixNode{
			kind:    nodeStatic,
			prefix:  child.prefix[:lcp],
			indices: string(child.prefix[lcp]),
			children: []*radixNode{
				child,
			},
		}
		child.prefix = child.prefix[lcp:]
		cur.children[idx] = split
		if lcp == len(lit) {
			return split
		}
		newChild := &radixNode{
			kind:   nodeStatic,
			prefix: lit[lcp:],
		}
		split.addStaticChild(newChild)
		return newChild
	}
	return cur
}

func (r *radixRouter) add(method, normPath string, entry *routeEntry) {
	tokens, paramNames, staticPath, isStatic := parseRoutePattern(normPath)
	entry.paramNames = paramNames

	r.mu.Lock()
	defer r.mu.Unlock()

	idx := methodIndex(method)
	if isStatic {
		var m map[string]*routeEntry
		if idx >= 0 {
			m = r.static[idx]
			if m == nil {
				m = make(map[string]*routeEntry)
				r.static[idx] = m
			}
		} else {
			if r.customStatic == nil {
				r.customStatic = make(map[string]map[string]*routeEntry)
			}
			m = r.customStatic[method]
			if m == nil {
				m = make(map[string]*routeEntry)
				r.customStatic[method] = m
				r.ensureCustomMethodLocked(method)
			}
		}
		if _, exists := m[staticPath]; exists {
			panic(fmt.Sprintf("duplicate route pattern: %s %s", method, normPath))
		}
		m[staticPath] = entry
		return
	}

	var root *radixNode
	if idx >= 0 {
		root = r.trees[idx]
		if root == nil {
			root = &radixNode{kind: nodeStatic}
			r.trees[idx] = root
		}
	} else {
		if r.customTrees == nil {
			r.customTrees = make(map[string]*radixNode)
		}
		root = r.customTrees[method]
		if root == nil {
			root = &radixNode{kind: nodeStatic}
			r.customTrees[method] = root
			r.ensureCustomMethodLocked(method)
		}
	}

	cur := root
	for _, tok := range tokens {
		switch tok.kind {
		case nodeStatic:
			cur = cur.insertStatic(tok.literal)
		case nodeParam:
			if cur.paramChild == nil {
				cur.paramChild = &radixNode{kind: nodeParam}
			}
			cur = cur.paramChild
		case nodeCatchAll:
			if cur.catchAllChild == nil {
				cur.catchAllChild = &radixNode{kind: nodeCatchAll}
			}
			cur = cur.catchAllChild
		}
	}
	if cur.entry != nil {
		panic(fmt.Sprintf("duplicate or conflicting route pattern: %s %s", method, normPath))
	}
	cur.entry = entry
}

func (r *radixRouter) ensureCustomMethodLocked(method string) {
	for _, m := range r.customList {
		if m == method {
			return
		}
	}
	r.customList = append(r.customList, method)
}

func matchRadixNode(n *radixNode, rem string, params *RouteParams) *routeEntry {
	if n == nil {
		return nil
	}
	if n.prefix != "" {
		if len(rem) < len(n.prefix) || rem[:len(n.prefix)] != n.prefix {
			return nil
		}
		rem = rem[len(n.prefix):]
	}
	if rem == "" {
		if n.entry != nil {
			return n.entry
		}
		// Subtree catch-all also matches empty tail (e.g., /files/ against /files/{path...}).
		if n.catchAllChild != nil && n.catchAllChild.entry != nil {
			if params != nil {
				params.Values = append(params.Values, "")
			}
			return n.catchAllChild.entry
		}
		return nil
	}

	// 1. Static child (highest precedence).
	if len(n.indices) > 0 {
		if _, child := n.getStaticChild(rem[0]); child != nil {
			if e := matchRadixNode(child, rem, params); e != nil {
				return e
			}
		}
	}

	// 2. Single-segment parameter child.
	if n.paramChild != nil && rem[0] != '/' {
		segEnd := strings.IndexByte(rem, '/')
		var seg, tail string
		if segEnd < 0 {
			seg = rem
		} else {
			seg = rem[:segEnd]
			tail = rem[segEnd:]
		}
		savedLen := 0
		if params != nil {
			savedLen = len(params.Values)
			params.Values = append(params.Values, seg)
		}
		if e := matchRadixNode(n.paramChild, tail, params); e != nil {
			return e
		}
		if params != nil {
			params.Values = params.Values[:savedLen]
		}
	}

	// 3. Catch-all child (lowest precedence).
	if n.catchAllChild != nil && n.catchAllChild.entry != nil {
		if params != nil {
			params.Values = append(params.Values, rem)
		}
		return n.catchAllChild.entry
	}
	return nil
}

// matchTrailingSlashCatchAll checks without allocations whether (rem + "/") hits a catch-all node.
func matchTrailingSlashCatchAll(n *radixNode, rem string) bool {
	if n == nil {
		return false
	}
	if n.prefix != "" {
		if len(rem) == len(n.prefix)-1 &&
			n.prefix[len(rem)] == '/' &&
			n.prefix[:len(rem)] == rem &&
			n.catchAllChild != nil &&
			n.catchAllChild.entry != nil {
			return true
		}
		if len(rem) < len(n.prefix) || rem[:len(n.prefix)] != n.prefix {
			return false
		}
		rem = rem[len(n.prefix):]
	}
	if rem == "" {
		_, child := n.getStaticChild('/')
		return child != nil && child.prefix == "/" &&
			child.catchAllChild != nil && child.catchAllChild.entry != nil
	}
	if len(n.indices) > 0 {
		if _, child := n.getStaticChild(rem[0]); child != nil {
			if matchTrailingSlashCatchAll(child, rem) {
				return true
			}
		}
	}
	if n.paramChild != nil && rem[0] != '/' {
		segEnd := strings.IndexByte(rem, '/')
		if segEnd < 0 {
			// Virtual trailing '/' starts right after this parameter segment.
			_, child := n.paramChild.getStaticChild('/')
			if child != nil && child.prefix == "/" &&
				child.catchAllChild != nil && child.catchAllChild.entry != nil {
				return true
			}
		} else if matchTrailingSlashCatchAll(n.paramChild, rem[segEnd:]) {
			return true
		}
	}
	return false
}

func (r *radixRouter) lookupByIndex(idx int, method, path string, params *RouteParams) *routeEntry {
	if idx >= 0 {
		if m := r.static[idx]; m != nil {
			if e := m[path]; e != nil {
				return e
			}
		}
		if root := r.trees[idx]; root != nil {
			return matchRadixNode(root, path, params)
		}
		return nil
	}
	if r.customStatic != nil {
		if m := r.customStatic[method]; m != nil {
			if e := m[path]; e != nil {
				return e
			}
		}
	}
	if r.customTrees != nil {
		if root := r.customTrees[method]; root != nil {
			return matchRadixNode(root, path, params)
		}
	}
	return nil
}

func (r *radixRouter) fillParamKeys(entry *routeEntry, params *RouteParams) {
	n := len(entry.paramNames)
	if n == 0 || params == nil {
		return
	}
	if cap(params.Keys) < n {
		params.Keys = make([]string, n)
	} else {
		params.Keys = params.Keys[:n]
	}
	copy(params.Keys, entry.paramNames)
}

func (r *radixRouter) lookup(method, path string, params *RouteParams) (entry *routeEntry, redirectPath string, allow string) {
	if path == "" {
		path = "/"
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	idx := methodIndex(method)
	if e := r.lookupByIndex(idx, method, path, params); e != nil {
		r.fillParamKeys(e, params)
		return e, "", ""
	}
	// GET routes implicitly serve HEAD unless an explicit HEAD route exists.
	if idx == methodIdxHEAD {
		if e := r.lookupByIndex(methodIdxGET, http.MethodGet, path, params); e != nil {
			r.fillParamKeys(e, params)
			return e, "", ""
		}
	}
	if idx != methodIdxAny {
		if e := r.lookupByIndex(methodIdxAny, "", path, params); e != nil {
			r.fillParamKeys(e, params)
			return e, "", ""
		}
	}

	// Subtree trailing-slash redirect (e.g., /dir -> /dir/ for /dir/{path...}).
	if path[len(path)-1] != '/' {
		if idx >= 0 && r.trees[idx] != nil && matchTrailingSlashCatchAll(r.trees[idx], path) {
			return nil, path + "/", ""
		}
		if idx == methodIdxHEAD && r.trees[methodIdxGET] != nil && matchTrailingSlashCatchAll(r.trees[methodIdxGET], path) {
			return nil, path + "/", ""
		}
		if idx < 0 && r.customTrees != nil {
			if root := r.customTrees[method]; root != nil && matchTrailingSlashCatchAll(root, path) {
				return nil, path + "/", ""
			}
		}
		if r.trees[methodIdxAny] != nil && matchTrailingSlashCatchAll(r.trees[methodIdxAny], path) {
			return nil, path + "/", ""
		}
	}

	// Probe other methods for 405 Method Not Allowed (zero allocations on 404).
	allow = r.probeAllowedMethodsLocked(idx, method, path)
	return nil, "", allow
}

func (r *radixRouter) probeAllowedMethodsLocked(skipIdx int, skipMethod, path string) string {
	var matched [8]bool
	anyMatch := false
	for i := 0; i < 8; i++ {
		if i == skipIdx {
			continue
		}
		if r.lookupByIndex(i, stdMethodNames[i], path, nil) != nil {
			matched[i] = true
			anyMatch = true
			if i == methodIdxGET {
				matched[methodIdxHEAD] = true
			}
		}
	}
	var customMatched []string
	for _, cm := range r.customList {
		if cm == skipMethod {
			continue
		}
		if r.lookupByIndex(-1, cm, path, nil) != nil {
			customMatched = append(customMatched, cm)
			anyMatch = true
		}
	}
	if !anyMatch {
		return ""
	}
	var b strings.Builder
	b.Grow(32)
	wrote := false
	for i := 0; i < 8; i++ {
		if !matched[i] {
			continue
		}
		if wrote {
			b.WriteString(", ")
		}
		b.WriteString(stdMethodNames[i])
		wrote = true
	}
	for _, cm := range customMatched {
		if wrote {
			b.WriteString(", ")
		}
		b.WriteString(cm)
		wrote = true
	}
	return b.String()
}
