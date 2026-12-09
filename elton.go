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
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/textproto"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vicanso/hes"
	"github.com/vicanso/keygrip"
)

// Status is the running status of elton
type Status int32

const (
	// StatusRunning running status
	StatusRunning Status = iota
	// StatusClosing closing status
	StatusClosing
	// StatusClosed closed status
	StatusClosed
)

// DefaultReadHeaderTimeout default read header timeout for http server created by New.
const DefaultReadHeaderTimeout = 10 * time.Second

var canonContentLength = textproto.CanonicalMIMEHeaderKey(HeaderContentLength)

// ErrServerNotInitialized the http server of elton is not initialized
var ErrServerNotInitialized = errors.New("server is not initialized")

type (
	// Skipper check for skip middleware
	Skipper func(c *Context) bool
	// RouterInfo router's info
	RouterInfo struct {
		Method string `json:"method,omitempty"`
		Route  string `json:"route,omitempty"`
	}
	// Elton web framework instance
	Elton struct {
		// Server http server
		Server *http.Server
		// ErrorHandler set the function for error handler
		ErrorHandler ErrorHandler
		// NotFoundHandler set the function for not found handler
		NotFoundHandler http.HandlerFunc
		// MethodNotAllowedHandler set the function for method not allowed handler
		MethodNotAllowedHandler http.HandlerFunc
		// GenerateID generate id function, will use it to create context's id
		GenerateID GenerateID
		// EnableTrace enable trace
		EnableTrace bool
		// SignedKeys signed keys
		SignedKeys SignedKeysGenerator
		// TrustedProxies restricts which remote addresses are trusted for X-Forwarded-For / X-Real-IP.
		// nil preserves legacy behavior; non-nil empty slice trusts no proxies (always RemoteAddr).
		TrustedProxies []netip.Prefix

		// status of elton
		status atomic.Int32
		// router is the built-in zero-alloc radix router.
		router *radixRouter
		// fallbacks caches global middleware + 404/405 terminal chains.
		fallbacks atomic.Pointer[fallbackEntries]
		// routers all router infos
		routers []RouterInfo
		// middlewares middleware function
		middlewares []Handler
		// preMiddlewares pre middleware function
		preMiddlewares []PreHandler
		errorListeners []ErrorListener
		traceListeners []TraceListener
		// doneListeners request done
		doneListeners []DoneListener
		// beforeListeners before request handle
		beforeListeners []BeforeListener
		// functionInfos the function address:name map
		functionInfos map[uintptr]string
		// functionInfosMutex protects functionInfos for concurrent access
		functionInfosMutex sync.RWMutex
		// funcNameVer increments whenever SetFunctionName updates functionInfos.
		funcNameVer atomic.Uint64
		// keygrip cache: lock-free fast path via atomic.Pointer; kgMu serializes rebuilds.
		kgMu    sync.Mutex
		kgCache atomic.Pointer[cachedKeygrip]
		ctxPool sync.Pool
	}

	cachedKeygrip struct {
		keys []string
		kg   *keygrip.Keygrip
	}

	fallbackEntries struct {
		notFound         *routeEntry
		methodNotAllowed *routeEntry
		redirect         *routeEntry
	}

	// Router router
	Router struct {
		Method     string    `json:"method,omitempty"`
		Path       string    `json:"path,omitempty"`
		HandleList []Handler `json:"-"`
	}
	// Group group router
	Group struct {
		Path        string
		HandlerList []Handler
		routers     []*Router
		children    []*Group
	}
	// ErrorHandler error handle function
	ErrorHandler func(*Context, error)
	// GenerateID generate context id
	GenerateID func() string
	// Handler elton handle function
	Handler func(*Context) error
	// ErrorListener error listener function
	ErrorListener func(*Context, error)
	// TraceListener trace listener
	TraceListener func(*Context, TraceInfos)
	// DoneListener request done listener
	DoneListener func(*Context)
	// BeforeListener before request handle listener
	BeforeListener func(*Context)
	// PreHandler pre handler
	PreHandler func(*http.Request)
)

var _ http.Handler = (*Elton)(nil)
var _ context.Context = (*Context)(nil)

// DefaultSkipper default skipper function
func DefaultSkipper(c *Context) bool {
	return c.Committed
}

// New returns a new elton instance
func New() *Elton {
	e := NewWithoutServer()
	s := &http.Server{
		Handler:           e,
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
	}
	e.Server = s
	return e
}

// NewWithoutServer returns a new elton instance without http server
func NewWithoutServer() *Elton {
	e := &Elton{
		router:        newRadixRouter(),
		functionInfos: make(map[uintptr]string),
	}
	e.funcNameVer.Store(1)
	e.ctxPool.New = func() any {
		c := &Context{
			elton:        e,
			Params:       new(RouteParams),
			handlerIndex: -1,
		}
		c.initBoundNext()
		return c
	}
	e.rebuildFallbacks()
	return e
}

// NewGroup returns a new  router group
func NewGroup(path string, handlerList ...Handler) *Group {
	return &Group{
		Path:        path,
		HandlerList: handlerList,
	}
}

// IsIntranet reports whether s is a loopback, private, or link-local address.
// Invalid or empty values return false.
func IsIntranet(s string) bool {
	ip := net.ParseIP(s)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// SetTrustedProxies configures CIDRs/IPs whose X-Forwarded-For / X-Real-IP headers are trusted.
// Calling SetTrustedProxies() with no arguments sets an empty allowlist (trust no proxies).
func (e *Elton) SetTrustedProxies(cidrs ...string) error {
	if len(cidrs) == 0 {
		e.TrustedProxies = []netip.Prefix{}
		return nil
	}
	prefixes := make([]netip.Prefix, 0, len(cidrs))
	for _, s := range cidrs {
		s = strings.TrimSpace(s)
		if p, err := netip.ParsePrefix(s); err == nil {
			addr := p.Addr().Unmap()
			// Preserve prefix length adjusted for unmapped IPv4-in-IPv6 if needed.
			if p.Addr().Is4In6() && p.Bits() >= 96 {
				p = netip.PrefixFrom(addr, p.Bits()-96)
			}
			prefixes = append(prefixes, p)
			continue
		}
		addr, err := netip.ParseAddr(s)
		if err != nil {
			return fmt.Errorf("invalid trusted proxy %q: %w", s, err)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	e.TrustedProxies = prefixes
	return nil
}

// SetFunctionName sets the name of handler function,
// it will use to http timing
func (e *Elton) SetFunctionName(fn any, name string) {
	p := reflect.ValueOf(fn).Pointer()
	e.functionInfosMutex.Lock()
	if e.functionInfos == nil {
		e.functionInfos = make(map[uintptr]string)
	}
	e.functionInfos[p] = name
	e.functionInfosMutex.Unlock()
	e.funcNameVer.Add(1)
}

// GetFunctionName return the name of handler function
func (e *Elton) GetFunctionName(fn any) string {
	p := reflect.ValueOf(fn).Pointer()
	e.functionInfosMutex.RLock()
	var name string
	if e.functionInfos != nil {
		name = e.functionInfos[p]
	}
	e.functionInfosMutex.RUnlock()
	if name != "" {
		return name
	}
	return runtime.FuncForPC(p).Name()
}

// ensureFunctionName returns the handler name, caching runtime name if unset.
func (e *Elton) ensureFunctionName(fn any) string {
	p := reflect.ValueOf(fn).Pointer()
	e.functionInfosMutex.RLock()
	var name string
	if e.functionInfos != nil {
		name = e.functionInfos[p]
	}
	e.functionInfosMutex.RUnlock()
	if name != "" {
		return name
	}
	name = runtime.FuncForPC(p).Name()
	e.functionInfosMutex.Lock()
	if e.functionInfos == nil {
		e.functionInfos = make(map[uintptr]string)
	}
	// double-check：并发 ensure 时只写一次
	if existing := e.functionInfos[p]; existing != "" {
		name = existing
	} else {
		e.functionInfos[p] = name
	}
	e.functionInfosMutex.Unlock()
	return name
}

// functionNameLocked resolves name; caller must hold functionInfosMutex (RLock).
func (e *Elton) functionNameLocked(fn Handler) string {
	p := reflect.ValueOf(fn).Pointer()
	if e.functionInfos != nil {
		if name := e.functionInfos[p]; name != "" {
			return name
		}
	}
	return runtime.FuncForPC(p).Name()
}

func (entry *routeEntry) getHandlerNames(e *Elton) []string {
	ver := e.funcNameVer.Load()
	entry.namesMu.RLock()
	if entry.nameVer == ver && len(entry.handlerNames) == len(entry.handlers) {
		names := entry.handlerNames
		entry.namesMu.RUnlock()
		return names
	}
	entry.namesMu.RUnlock()

	entry.namesMu.Lock()
	defer entry.namesMu.Unlock()
	ver = e.funcNameVer.Load()
	if entry.nameVer == ver && len(entry.handlerNames) == len(entry.handlers) {
		return entry.handlerNames
	}
	names := make([]string, len(entry.handlers))
	e.functionInfosMutex.RLock()
	for i, fn := range entry.handlers {
		names[i] = e.functionNameLocked(fn)
	}
	e.functionInfosMutex.RUnlock()
	entry.handlerNames = names
	entry.nameVer = ver
	return names
}

// keygrip returns a cached keygrip for SignedKeys, rebuilding when keys change.
func (e *Elton) keygrip() *keygrip.Keygrip {
	if e.SignedKeys == nil {
		return nil
	}
	keys := e.SignedKeys.Keys()
	if len(keys) == 0 {
		return nil
	}
	if cur := e.kgCache.Load(); cur != nil && slices.Equal(cur.keys, keys) {
		return cur.kg
	}
	e.kgMu.Lock()
	defer e.kgMu.Unlock()
	if cur := e.kgCache.Load(); cur != nil && slices.Equal(cur.keys, keys) {
		return cur.kg
	}
	next := &cachedKeygrip{
		keys: slices.Clone(keys),
		kg:   keygrip.New(keys),
	}
	e.kgCache.Store(next)
	return next.kg
}

// ListenAndServe listens the addr and serve http,
// it returns ErrServerNotInitialized if the server of elton is nil.
func (e *Elton) ListenAndServe(addr string) error {
	if e.Server == nil {
		return ErrServerNotInitialized
	}
	e.Server.Addr = addr
	return e.Server.ListenAndServe()
}

// ListenAndServeTLS listens the addr and serve https,
// it returns ErrServerNotInitialized if the server of elton is nil.
func (e *Elton) ListenAndServeTLS(addr, certFile, keyFile string) error {
	if e.Server == nil {
		return ErrServerNotInitialized
	}
	e.Server.Addr = addr
	return e.Server.ListenAndServeTLS(certFile, keyFile)
}

// Serve serves http server,
// it returns ErrServerNotInitialized if the server of elton is nil.
func (e *Elton) Serve(l net.Listener) error {
	if e.Server == nil {
		return ErrServerNotInitialized
	}
	return e.Server.Serve(l)
}

// Close closes the http server
func (e *Elton) Close() error {
	if e.Server == nil {
		return ErrServerNotInitialized
	}
	return e.Server.Close()
}

// Shutdown gracefully shuts down the http server without
// interrupting any active connections
func (e *Elton) Shutdown(ctx context.Context) error {
	if e.Server == nil {
		return ErrServerNotInitialized
	}
	return e.Server.Shutdown(ctx)
}

// GracefulClose closes the http server gracefully.
// It sets the status to be closing (rejecting new requests with 503),
// waits for the delay, then shuts down the server.
// ctx取消时停止等待并立即进入shutdown（此时Shutdown会关闭监听
// 并立即返回ctx.Err，不再等待活跃连接处理完成）。
func (e *Elton) GracefulClose(ctx context.Context, delay time.Duration) error {
	e.status.Store(int32(StatusClosing))
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
	}
	e.status.Store(int32(StatusClosed))
	return e.Shutdown(ctx)
}

// Status returns status of elton
func (e *Elton) Status() Status {
	return Status(e.status.Load())
}

// Closing judge the status whether is closing
func (e *Elton) Closing() bool {
	return e.Status() == StatusClosing
}

// Running judge the status whether is running
func (e *Elton) Running() bool {
	return e.Status() == StatusRunning
}

func (e *Elton) notFoundTerminal(c *Context) error {
	c.StatusCode = http.StatusNotFound
	c.Committed = true
	n := e.notFound(c.Response, c.Request)
	c.AddWrittenBytes(int64(n))
	return nil
}

func (e *Elton) methodNotAllowedTerminal(c *Context) error {
	if c.allowHeader != "" {
		c.SetHeader("Allow", c.allowHeader)
	}
	c.StatusCode = http.StatusMethodNotAllowed
	c.Committed = true
	n := e.methodNotAllowed(c.Response, c.Request)
	c.AddWrittenBytes(int64(n))
	return nil
}

func sanitizeRedirectPath(path string) string {
	for strings.HasPrefix(path, "//") {
		path = path[1:]
	}
	return path
}

func (e *Elton) redirectTerminal(c *Context) error {
	target := sanitizeRedirectPath(c.redirectTarget)
	if c.Request != nil && c.Request.URL != nil && c.Request.URL.RawQuery != "" {
		target += "?" + c.Request.URL.RawQuery
	}
	c.StatusCode = http.StatusMovedPermanently
	c.Committed = true
	http.Redirect(c.Response, c.Request, target, http.StatusMovedPermanently)
	return nil
}

func (e *Elton) rebuildFallbacks() {
	n := len(e.middlewares)
	nfHandlers := make([]Handler, n+1)
	copy(nfHandlers, e.middlewares)
	nfHandlers[n] = e.notFoundTerminal

	mnaHandlers := make([]Handler, n+1)
	copy(mnaHandlers, e.middlewares)
	mnaHandlers[n] = e.methodNotAllowedTerminal

	redirectHandlers := make([]Handler, n+1)
	copy(redirectHandlers, e.middlewares)
	redirectHandlers[n] = e.redirectTerminal

	e.fallbacks.Store(&fallbackEntries{
		notFound:         &routeEntry{handlers: nfHandlers},
		methodNotAllowed: &routeEntry{handlers: mnaHandlers},
		redirect:         &routeEntry{handlers: redirectHandlers},
	})
}

// ServeHTTP http handler
func (e *Elton) ServeHTTP(resp http.ResponseWriter, req *http.Request) {
	status := e.Status()
	// 非运行中的状态
	if status != StatusRunning {
		resp.WriteHeader(http.StatusServiceUnavailable)
		_, err := fmt.Fprintf(resp, "service is not available, status is %d", status)
		if err != nil {
			e.emitError(resp, req, err)
		}
		return
	}
	for _, preHandler := range e.preMiddlewares {
		preHandler(req)
	}

	c := e.ctxPool.Get().(*Context)
	c.Reset()
	c.Request = req
	c.Response = resp
	defer func() {
		if c.isReuse() {
			e.ctxPool.Put(c)
		}
	}()

	entry, redirectPath, allow := e.router.lookup(req.Method, req.URL.Path, c.Params)
	if redirectPath != "" {
		c.redirectTarget = redirectPath
		fb := e.fallbacks.Load()
		if fb != nil && fb.redirect != nil {
			entry = fb.redirect
		} else {
			_ = e.redirectTerminal(c)
			return
		}
	} else if entry == nil {
		fb := e.fallbacks.Load()
		if allow != "" {
			c.allowHeader = allow
			if fb != nil {
				entry = fb.methodNotAllowed
			} else {
				_ = e.methodNotAllowedTerminal(c)
				return
			}
		} else {
			if fb != nil {
				entry = fb.notFound
			} else {
				_ = e.notFoundTerminal(c)
				return
			}
		}
	}

	e.executeChain(c, entry)
}

func (e *Elton) executeChain(c *Context, entry *routeEntry) {
	c.handlers = entry.handlers
	c.handlerIndex = -1
	c.Route = entry.route

	if e.GenerateID != nil {
		c.ID = e.GenerateID()
	}
	if len(e.beforeListeners) > 0 {
		e.emitBefore(c)
	}
	if len(e.doneListeners) > 0 {
		defer e.emitDone(c)
	}

	if e.EnableTrace {
		handlers := entry.handlers
		maxNext := len(handlers)
		c.traceVal = Trace{
			Infos: c.traceInfosBuf[:0],
		}
		if cap(c.traceVal.Infos) < maxNext {
			c.traceVal.Infos = make(TraceInfos, 0, maxNext)
			c.traceInfosBuf = c.traceVal.Infos
		}
		if cap(c.traceBuf) < maxNext {
			c.traceBuf = make([]TraceInfo, maxNext)
		} else {
			c.traceBuf = c.traceBuf[:maxNext]
		}
		trace := &c.traceVal
		c.activeTrace = trace
		c.WithContext(context.WithValue(c.Context(), ContextTraceKey, trace))
		c.handlerNames = entry.getHandlerNames(e)
	}

	err := c.Next()
	if c.activeTrace != nil {
		c.activeTrace.Calculate()
		if len(e.traceListeners) > 0 {
			e.EmitTrace(c, c.activeTrace.Infos)
		}
	}
	if err != nil {
		e.EmitError(c, err)
	}
	// 如果已commit 表示返回数据已设置，无需处理
	if c.Committed {
		return
	}
	c.Committed = true
	// 如果出错则触发出错处理，返回
	if err != nil {
		// 出错时reader body不会被输出，关闭避免资源泄漏
		c.closeReaderBody()
		e.error(c, err)
		return
	}
	// 需要在设置status code之前设置响应长度
	if c.BodyBuffer != nil {
		// BodyBuffer优先输出，若Body为未使用的reader则关闭
		c.closeReaderBody()
		c.Response.Header()[canonContentLength] = []string{strconv.Itoa(c.BodyBuffer.Len())}
	}
	if c.StatusCode != 0 {
		c.Response.WriteHeader(c.StatusCode)
	}
	if c.BodyBuffer != nil {
		n, responseErr := c.Response.Write(c.BodyBuffer.Bytes())
		c.AddWrittenBytes(int64(n))
		if responseErr != nil {
			e.EmitError(c, responseErr)
		}
	} else if c.IsReaderBody() {
		r, _ := c.Body.(io.Reader)
		_, pipeErr := c.Pipe(r)
		if pipeErr != nil {
			e.EmitError(c, pipeErr)
		}
	} else if wt, ok := c.Body.(io.WriterTo); ok {
		n, writeErr := wt.WriteTo(c.Response)
		c.AddWrittenBytes(n)
		if writeErr != nil {
			e.EmitError(c, writeErr)
		}
	}
}

// Routers returns routers of elton
func (e *Elton) Routers() []RouterInfo {
	return slices.Clone(e.routers)
}

// Handle adds http handle function.
// 注册时将当时的全局中间件（Use）与该路由 handler 快照合并为一条固定执行链；
// 请求到达时通过 c.Next() 推进（洋葱模型），Next 使用 Context 上复用的 boundNext，
// 避免每请求分配闭包：
//   - 任一环节返回 error 则中断，触发 error 监听器并输出错误响应；
//   - c.Committed 为 true 时 Next 短路，不再执行后续 handler；
//   - 链执行完成后，统一将 BodyBuffer（或 reader 类型的 Body）写出至响应。
//
// path 支持 {name}、{name...}、{$}，并兼容段首 :name 与末尾 /*（分别转为 {name}、{path...}）。
// 冲突或重复的 pattern 会 panic。
//
// 注意：应在 Listen 前完成 Use + 路由注册。某路由注册之后再 Use 的中间件
// 不会作用于该路由（链在 Handle 时已快照）。
func (e *Elton) Handle(method, path string, handlerList ...Handler) *Elton {
	for _, fn := range handlerList {
		e.ensureFunctionName(fn)
	}

	path = normalizeRoutePath(path)

	// Snapshot: later e.Use does not change already-registered routes.
	handlers := make([]Handler, 0, len(e.middlewares)+len(handlerList))
	handlers = append(handlers, e.middlewares...)
	handlers = append(handlers, handlerList...)

	entry := &routeEntry{
		route:    path,
		handlers: handlers,
	}
	e.router.add(method, path, entry)

	e.routers = append(e.routers, RouterInfo{
		Method: method,
		Route:  path,
	})
	return e
}

// GET adds http get method handle
func (e *Elton) GET(path string, handlerList ...Handler) *Elton {
	return e.Handle(http.MethodGet, path, handlerList...)
}

// POST adds http post method handle
func (e *Elton) POST(path string, handlerList ...Handler) *Elton {
	return e.Handle(http.MethodPost, path, handlerList...)
}

// PUT adds http put method handle
func (e *Elton) PUT(path string, handlerList ...Handler) *Elton {
	return e.Handle(http.MethodPut, path, handlerList...)
}

// PATCH adds http patch method handle
func (e *Elton) PATCH(path string, handlerList ...Handler) *Elton {
	return e.Handle(http.MethodPatch, path, handlerList...)
}

// DELETE adds http delete method handle
func (e *Elton) DELETE(path string, handlerList ...Handler) *Elton {
	return e.Handle(http.MethodDelete, path, handlerList...)
}

// HEAD adds http head method handle
func (e *Elton) HEAD(path string, handlerList ...Handler) *Elton {
	return e.Handle(http.MethodHead, path, handlerList...)
}

// OPTIONS adds http options method handle
func (e *Elton) OPTIONS(path string, handlerList ...Handler) *Elton {
	return e.Handle(http.MethodOptions, path, handlerList...)
}

// TRACE adds http trace method handle
func (e *Elton) TRACE(path string, handlerList ...Handler) *Elton {
	return e.Handle(http.MethodTrace, path, handlerList...)
}

// ALL adds http all method handle
func (e *Elton) ALL(path string, handlerList ...Handler) *Elton {
	return e.Multi(methods, path, handlerList...)
}

// Any registers handlerList to match any HTTP method for path.
func (e *Elton) Any(path string, handlerList ...Handler) *Elton {
	return e.Handle("", path, handlerList...)
}

// Multi adds multi method
func (e *Elton) Multi(methods []string, path string, handlerList ...Handler) *Elton {
	for _, method := range methods {
		e.Handle(method, path, handlerList...)
	}
	return e
}

// Use adds middleware handler function to elton's middleware list
func (e *Elton) Use(handlerList ...Handler) *Elton {
	for _, fn := range handlerList {
		e.ensureFunctionName(fn)
	}
	e.middlewares = append(e.middlewares, handlerList...)
	e.rebuildFallbacks()
	return e
}

// UseWithName adds middleware and set handler function's name
func (e *Elton) UseWithName(handler Handler, name string) *Elton {
	e.SetFunctionName(handler, name)
	return e.Use(handler)
}

// Pre adds pre middleware function handler to elton's pre middleware list
func (e *Elton) Pre(handlerList ...PreHandler) *Elton {
	e.preMiddlewares = append(e.preMiddlewares, handlerList...)
	return e
}

// notFound not found handle
func (e *Elton) notFound(resp http.ResponseWriter, req *http.Request) int {
	if e.NotFoundHandler != nil {
		e.NotFoundHandler(resp, req)
		return 0
	}
	resp.WriteHeader(http.StatusNotFound)
	n, err := resp.Write([]byte("Not Found"))
	if err != nil {
		e.emitError(resp, req, err)
	}
	return n
}

// methodNotAllowed method not allowed handle
func (e *Elton) methodNotAllowed(resp http.ResponseWriter, req *http.Request) int {
	if e.MethodNotAllowedHandler != nil {
		e.MethodNotAllowedHandler(resp, req)
		return 0
	}
	resp.WriteHeader(http.StatusMethodNotAllowed)
	n, err := resp.Write([]byte("Method Not Allowed"))
	if err != nil {
		e.emitError(resp, req, err)
	}
	return n
}

// error error handle
func (e *Elton) error(c *Context, err error) *Elton {
	// 出错时清除部分响应头
	h := c.Header()
	h.Del(HeaderETag)
	h.Del(HeaderLastModified)
	h.Del(HeaderContentEncoding)
	h.Del(HeaderContentLength)
	if e.ErrorHandler != nil {
		e.ErrorHandler(c, err)
		return e
	}

	resp := c.Response
	status := http.StatusInternalServerError
	message := err.Error()
	he := &hes.Error{}
	if errors.As(err, &he) {
		status = he.StatusCode
		message = he.Error()
	}
	c.StatusCode = status
	resp.WriteHeader(status)
	n, err := resp.Write([]byte(message))
	c.AddWrittenBytes(int64(n))
	if err != nil {
		e.EmitError(c, err)
	}
	return e
}

// EmitError emits an error event, it will call the listen functions of error event
func (e *Elton) EmitError(c *Context, err error) *Elton {
	lns := e.errorListeners
	for _, ln := range lns {
		ln(c, err)
	}
	return e
}

func (e *Elton) emitError(resp http.ResponseWriter, req *http.Request, err error) {
	e.EmitError(&Context{
		Request:  req,
		Response: resp,
		elton:    e,
	}, err)
}

// OnError adds listen to error event
func (e *Elton) OnError(ln ErrorListener) *Elton {
	e.errorListeners = append(e.errorListeners, ln)
	return e
}

// EmitTrace emits a trace event, it will call the listen functions of trace event
func (e *Elton) EmitTrace(c *Context, infos TraceInfos) *Elton {
	lns := e.traceListeners
	for _, ln := range lns {
		ln(c, infos)
	}
	return e
}

// OnTrace adds listen to trace event
func (e *Elton) OnTrace(ln TraceListener) *Elton {
	e.traceListeners = append(e.traceListeners, ln)
	return e
}

// OnDone adds listen to request done, it will be triggered
// when the request handle is done
func (e *Elton) OnDone(ln DoneListener) *Elton {
	e.doneListeners = append(e.doneListeners, ln)
	return e
}

func (e *Elton) emitDone(c *Context) {
	for _, ln := range e.doneListeners {
		ln(c)
	}
}

// OnBefore adds listen to before request done(after pre middlewares, before middlewares)
func (e *Elton) OnBefore(ln BeforeListener) *Elton {
	e.beforeListeners = append(e.beforeListeners, ln)
	return e
}

func (e *Elton) emitBefore(c *Context) {
	for _, ln := range e.beforeListeners {
		ln(c)
	}
}

// AddGroup adds the group and its sub groups to elton
func (e *Elton) AddGroup(groups ...*Group) *Elton {
	for _, g := range groups {
		for _, r := range g.routers {
			e.Handle(r.Method, r.Path, r.HandleList...)
		}
		e.AddGroup(g.children...)
	}
	return e
}

func (g *Group) merge(s2 []Handler) []Handler {
	s1 := g.HandlerList
	fns := make([]Handler, len(s1)+len(s2))
	copy(fns, s1)
	copy(fns[len(s1):], s2)
	return fns
}

// NewGroup returns a new sub group of the group,
// the path and handler list will be merged with the parent's.
// The sub group will be added to elton together with its parent
// by elton.AddGroup.
func (g *Group) NewGroup(path string, handlerList ...Handler) *Group {
	child := &Group{
		Path:        g.Path + path,
		HandlerList: g.merge(handlerList),
	}
	g.children = append(g.children, child)
	return child
}

// Use appends middleware handlers to the group.
// Handlers apply to routes and subgroups added after Use is called.
func (g *Group) Use(handlerList ...Handler) *Group {
	g.HandlerList = append(g.HandlerList, handlerList...)
	return g
}

// Handle adds a route handler for the specified HTTP method and path within the group.
func (g *Group) Handle(method, path string, handlerList ...Handler) *Group {
	g.routers = append(g.routers, &Router{
		Method:     method,
		Path:       g.Path + path,
		HandleList: g.merge(handlerList),
	})
	return g
}

// GET adds http get method handler to group
func (g *Group) GET(path string, handlerList ...Handler) *Group {
	return g.Handle(http.MethodGet, path, handlerList...)
}

// POST adds http post method handler to group
func (g *Group) POST(path string, handlerList ...Handler) *Group {
	return g.Handle(http.MethodPost, path, handlerList...)
}

// PUT adds http put method handler to group
func (g *Group) PUT(path string, handlerList ...Handler) *Group {
	return g.Handle(http.MethodPut, path, handlerList...)
}

// PATCH adds http patch method handler to group
func (g *Group) PATCH(path string, handlerList ...Handler) *Group {
	return g.Handle(http.MethodPatch, path, handlerList...)
}

// DELETE adds http delete method handler to group
func (g *Group) DELETE(path string, handlerList ...Handler) *Group {
	return g.Handle(http.MethodDelete, path, handlerList...)
}

// HEAD adds http head method handler to group
func (g *Group) HEAD(path string, handlerList ...Handler) *Group {
	return g.Handle(http.MethodHead, path, handlerList...)
}

// OPTIONS adds http options method handler to group
func (g *Group) OPTIONS(path string, handlerList ...Handler) *Group {
	return g.Handle(http.MethodOptions, path, handlerList...)
}

// TRACE adds http trace method handler to group
func (g *Group) TRACE(path string, handlerList ...Handler) *Group {
	return g.Handle(http.MethodTrace, path, handlerList...)
}

// ALL adds http all methods handler to group
func (g *Group) ALL(path string, handlerList ...Handler) *Group {
	return g.Multi(methods, path, handlerList...)
}

// Any registers handlerList to match any HTTP method for path within the group.
func (g *Group) Any(path string, handlerList ...Handler) *Group {
	return g.Handle("", path, handlerList...)
}

// Multi adds multi http methods handler to group
func (g *Group) Multi(methods []string, path string, handlerList ...Handler) *Group {
	for _, method := range methods {
		g.Handle(method, path, handlerList...)
	}
	return g
}

type trackedResponseWriter struct {
	http.ResponseWriter
	ctx         *Context
	wroteHeader bool
}

func (w *trackedResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *trackedResponseWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.ctx.StatusCode = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *trackedResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.wroteHeader = true
		if w.ctx.StatusCode == 0 {
			w.ctx.StatusCode = http.StatusOK
		}
	}
	n, err := w.ResponseWriter.Write(p)
	w.ctx.AddWrittenBytes(int64(n))
	return n, err
}

// WrapHandler adapts a standard http.Handler into an elton.Handler.
// It marks Context.Committed true and tracks status code and written bytes.
func WrapHandler(h http.Handler) Handler {
	if h == nil {
		panic(errors.New("http handler is nil"))
	}
	return func(c *Context) error {
		tw := trackedResponseWriter{
			ResponseWriter: c.Response,
			ctx:            c,
		}
		c.Committed = true
		h.ServeHTTP(&tw, c.Request)
		if !tw.wroteHeader && c.StatusCode == 0 {
			c.StatusCode = http.StatusOK
		}
		return nil
	}
}

// WrapHandlerFunc adapts a standard http.HandlerFunc into an elton.Handler.
func WrapHandlerFunc(fn http.HandlerFunc) Handler {
	if fn == nil {
		panic(errors.New("http handler func is nil"))
	}
	return WrapHandler(fn)
}

// Compose composes handler list as a handler
func Compose(handlerList ...Handler) Handler {
	max := len(handlerList)
	if max == 0 {
		panic(errors.New("handler function is required"))
	}
	return func(c *Context) (err error) {
		// 保存原有的next函数
		originalNext := c.Next
		index := -1
		// 新创建一个next的调用链
		c.Next = func() error {
			index++
			// 如果已执行成所有的next，则转回原有的调用链
			if index >= max {
				c.Next = originalNext
				return c.Next()
			}
			return handlerList[index](c)
		}
		return c.Next()
	}
}
