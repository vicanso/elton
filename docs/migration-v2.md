# Elton 2.0 迁移指南

Elton 2.0 是一次破坏性升级，模块路径变更为 `github.com/vicanso/elton/v2`，最低要求 **Go 1.27**。

```bash
go get github.com/vicanso/elton/v2
```

```go
import (
    "github.com/vicanso/elton/v2"
    "github.com/vicanso/elton/v2/middleware"
)
```

中间件的洋葱模型、`Handler func(*Context) error` 签名、`c.Next()` 调用链、`Body`/`BodyBuffer` 响应模型均保持不变，业务代码大部分无需调整。

## 核心包破坏性变更

### Context 类型 getter 改为泛型函数

`GetInt`/`GetInt64`/`GetString`/`GetBool`/`GetFloat32`/`GetFloat64`/`GetTime`/`GetDuration`/`GetStringSlice` 已删除，统一替换为泛型函数 `GetContextValue[T]`：

```go
// v1
value := c.GetString("account")
count := c.GetInt("count")

// v2
value := elton.GetContextValue[string](c, "account")
count := elton.GetContextValue[int](c, "count")
```

key 不存在或类型不匹配时返回 T 的零值，行为与 v1 一致。

### 生命周期 API

| v1 | v2 | 说明 |
|---|---|---|
| `Shutdown()` | `Shutdown(ctx context.Context)` | 直接透传给 `http.Server.Shutdown` |
| `GracefulClose(delay)` | `GracefulClose(ctx, delay)` | 等待期间可通过 ctx 取消，不再使用 `time.Sleep` 阻塞 |
| `ListenAndServe` / `ListenAndServeTLS` / `Serve` / `Close` | 同名 | Server 为 nil 时不再 panic，返回 `elton.ErrServerNotInitialized` |
| `GetStatus() int32` | `Status() Status` | 状态常量类型化为 `elton.Status`，并去掉 Get 前缀 |

### 移除的 API

- `Context.Push`（HTTP/2 Server Push 已被主流浏览器废弃），连带删除 `ErrNilResponse`、`ErrNotSupportPush`。
- 常量 `ReuseContextEnabled`、`ReuseContextDisabled`（内部实现细节，`DisableReuse()` 不受影响）。

### Group

- `GET`/`POST` 等方法现在返回 `*Group`，支持链式调用。
- 新增嵌套分组 `g.NewGroup(path, handlers...)`，子分组随父分组一起通过 `e.AddGroup` 注册。

```go
api := elton.NewGroup("/api", authMiddleware)
v1 := api.NewGroup("/v1")
v1.GET("/users", listUsers).POST("/users", createUser)
e.AddGroup(api)
```

### 命名规范化

按 Go 官方命名惯例（无参属性 getter 不加 Get 前缀、缩写词全大写、语义对齐标准库）调整以下符号：

| v1 | v2 | 说明 |
|---|---|---|
| `Elton.GetStatus()` | `Elton.Status()` | 属性 getter 去 Get 前缀 |
| `Elton.GetRouters()` | `Elton.Routers()` | 同上 |
| `Context.GetTrace()` | `Context.Trace()` | 与 `NewTrace()` 配对 |
| `elton.GetTrace(ctx)` | `elton.TraceFromContext(ctx)` | context 取值的生态惯例；**注意**：context 中无 trace 时返回**未挂载**的新 `*Trace`，不会写回 request context，业务打点请用 `c.NewTrace()` 或开启 `EnableTrace` |
| `SignedKeysGenerator.GetKeys()` | `Keys()` | 接口方法，自定义实现需同步修改 |
| `CacheCompressor.GetEncoding()` | `Encoding()` | 接口方法 |
| `CacheCompressor.GetCompression()` | `Compression()` | 接口方法 |
| `Context.ReadFile(key)` | `Context.ReadFormFile(key)` | 实为读取 multipart 上传文件，避免与 `os.ReadFile` 语义混淆 |
| `Context.GetSignedCookie(name)` | `Context.SignedCookieWithIndex(name)` | 名称体现"额外返回 key index"的差异 |
| `MultipartForm.Destroy()` | `MultipartForm.Close()` | 实现 `io.Closer` 惯例 |
| `middleware.EmbedFs` | `middleware.EmbedFS` | 缩写词全大写 |
| `middleware.NewLruStore` / `NewPeekLruStore` | `NewLRUStore` / `NewPeekLRUStore` | 缩写词全大写 |
| `middleware.NewDefaultStaticServe` | `middleware.NewFSStaticServe` | 语义为"使用默认 os 文件系统"，与其他 `NewDefaultXXX`（零配置）区分 |
| `TraceInfos.FilterDurationGT` | `TraceInfos.FilterDurationGreaterThan` | 避免非惯例缩写 |

注意：`GetHeader`/`SetHeader`/`GetRequestHeader`、`Context.Get/Set`、`GetClientIP(req)` 等**带 key 参数的查找型方法**符合标准库惯例（如 `http.Header.Get`），保持不变。另外提醒：elton 中裸名 `GetHeader`/`SetHeader` 操作的是**响应**头（与 gin 的 `c.GetHeader` 读请求头相反），读请求头请使用 `GetRequestHeader`。

### 新增核心能力（SSE / Group）

- `Context.SSE() (*SSEWriter, error)`：初始化 `text/event-stream` 流式响应（置 `Committed = true` 并立即 Flush），支持并发安全的 `Send`、`SendData`、`SendJSON`、`Comment`、`Flush`。
- `Group.Use(handlerList ...Handler) *Group`：向路由组动态追加组级中间件（作用于之后挂载的路由与子组）。
- `Elton.Any(path, handlers...)`、`Group.Any(path, handlers...)` 与 `Group.Handle(method, path, handlers...)`：补齐任意方法路由注册与分组底层通用注册入口。
- `Elton.TrustedProxies` / `SetTrustedProxies(cidrs ...string) error`：限制可信代理 CIDR/IP，防止客户端伪造 `X-Forwarded-For` / `X-Real-IP` 绕过限流与并发限制（传无参 `SetTrustedProxies()` 表示不信任任何代理；未配置保持向后兼容）。
- `WrapHandler(http.Handler)` / `WrapHandlerFunc(http.HandlerFunc)`：将标准 `net/http` 处理器适配为 `elton.Handler`，自动标记 `Committed` 并跟踪状态码与写出字节数（支持 `Unwrap` 与 `http.ResponseController`）。
- `Context.WrittenBytes() int64` / `AddWrittenBytes(n int64)`：统一记录与读取 `BodyBuffer`、`Pipe`、`io.WriterTo`、`SSE`、`WrapHandler`、`Recover` 与流式压缩/代理写出的实际响应字节数。
- `HTMLTemplate.EnableCache` / `ClearCache()`：内置按模板名/内容缓存已解析 `*template.Template`（跳过重复磁盘读与解析）。
- `elton.New()` 默认将 `Server.ReadHeaderTimeout` 设为 `DefaultReadHeaderTimeout`（`10s`），缓解 Slowloris 慢速请求头攻击。

### 路由：内置零分配 Radix 路由器（ADR-0001 / ADR-0002）

v2 内置自研零分配 Radix 路由器（见 [ADR-0001](./adr/0001-builtin-zero-alloc-radix-router.md) 与 [ADR-0002](./adr/0002-unmatched-routes-traverse-global-middleware.md)），保留 Go 1.22+ pattern 语法与兼容转换：

| 能力 | v1（chi 树） | v2（内置零分配 Radix 路由器） |
|---|---|---|
| 命名参数 | `{id}`、`:id` | `{id}`（`:id` 仍会自动转为 `{id}`） |
| 捕获剩余路径 | `/*`（参数名 `*`） | `{name...}`；末尾 `/*` 自动转为 `{path...}`，用 `Param("path")` 或 `Params.Values[0]` |
| 仅匹配根路径 | `GET /` | 注册 `"/"` 或 `/{$}` 仅精确匹配该路径 |
| 正则约束 | `{id:[0-9]+}`、段内混合 `{cat:[a-z]+}-{type}` | **不支持**，注册时 panic |
| 段内 `@` 等字面量混合 | `/article/@{user}` | **不支持**（wildcard 必须整段） |
| 重复 / 冲突注册 | 覆盖 / 忽略 | **panic** |
| `GET` 与 `HEAD` | 需分别注册 | 仅注册 `GET` 时隐式支持 `HEAD`（显式 `HEAD` 优先） |
| 子树尾斜杠 | 树匹配行为 | 对 `/{prefix}/{name...}` 无尾斜杠访问（如 `/files`）跨 Go 版本统一返回 `301 Moved Permanently` |
| 取参 | `c.Param` / `c.Params` | 路由匹配直接填充池化 `c.Params`（**不再写入 `Request.SetPathValue`**，业务统一使用 `c.Param(name)` 或 `c.Params`） |
| 未匹配 404 / 405 与 301 重定向 | 绕过全局中间件 | 404 / 405 与子树尾斜杠 301 重定向统一作为终端 handler 进入全局 `e.middlewares` 与 `OnBefore`/`OnDone` 管道（重定向并折叠前导 `//` 防止开放重定向）；`Allow` 仅在 405 终端设置，CORS 预检等可直接短路（204） |

```go
// 推荐写法
e.GET("/books/{id}", func(c *elton.Context) error {
    id := c.Param("id")
    c.Body = map[string]string{"id": id}
    return nil
})

// 捕获剩余路径
e.GET("/files/{path...}", handler)
// 兼容旧写法：e.GET("/files/*", ...) → 注册为 /files/{path...}
```

405 响应会自动探测允许的方法并在 405 终端写入 `Allow` 响应头，若外层 CORS 等中间件已处理 `OPTIONS` 预检则直接短路。

### 其它

- 所有导出签名中的 `interface{}` 改为 `any`（源码兼容）。
- `NewMultipartForm` 返回导出类型 `*MultipartForm`；**破坏性变化**：`MultipartForm.Reader()` 签名由 `(io.Reader, error)` 改为 `(io.ReadCloser, error)`，并在打开只读句柄前先关闭底层临时写文件句柄，同时 `Close()` 幂等清理写/读句柄与临时文件，彻底修复文件描述符泄漏。
- 默认错误处理使用 `errors.As` 判断 `*hes.Error`，经 `fmt.Errorf("%w")` 包装的错误现在也能被正确识别状态码。
- `SetFunctionName`/`GetFunctionName` 增加并发保护，可在服务运行期间安全注册路由。

## middleware 包破坏性变更

### 路由并发限制（原 RCL）改名

| v1 | v2 |
|---|---|
| `NewRCL` | `NewRouterConcurrentLimiter` |
| `RCLConfig` | `RouterConcurrentLimiterConfig` |
| `RCLLimiter` | `RouterConcurrencyLimiter` |
| `RCLLocalLimiter` | `LocalRouterConcurrencyLimiter` |
| `NewLocalLimiter` | `NewLocalRouterConcurrencyLimiter` |
| `ErrRCLCategory` | `ErrRouterConcurrentLimiterCategory` |
| `ErrRCLRequireLimiter` | `ErrRequireLimiter` |

### 导出返回类型

- `NewLRUStore` / `NewPeekLRUStore` 返回 `*LRUStore`（原为未导出 `*lruStore`，构造函数同步修正缩写大小写）。
- `NewEmbedStaticFS` 返回 `*EmbedStaticFS`，`NewTarFS` 返回 `*TarFS`。
- `MaxBytesReader` 返回 `io.ReadCloser`（与 `http.MaxBytesReader` 一致）。
- **`StaticFile` 接口的 `NewReader` 返回 `io.ReadCloser`**（原为 `io.Reader`）。自定义实现需同步调整：返回 `*os.File`、`fs.File` 等本身即满足；内存型 reader 用 `io.NopCloser` 包装即可。reader 的关闭由框架统一负责（见下方行为变化）。

### 压缩器统一

- 新增构造函数 `NewGzipCompressor()`、`NewBrCompressor()`、`NewZstdCompressor()`。
- `CacheGzipCompressor` / `CacheBrCompressor` / `CacheZstdCompressor` 改为内嵌对应的运行时压缩器，`Level`、`MinLength` 字段通过内嵌字段提升访问方式不变；但**结构体字面量**构造方式需调整：

```go
// v1
compressor := &middleware.CacheBrCompressor{Level: 6}

// v2
compressor := middleware.NewCacheBrCompressor()
compressor.Level = 6
```

### 新增与增强中间件

- **新增零依赖中间件**（`Recommended()` 仍保持 7 个核心中间件不变，按需 `e.Use` 启用）：
  - `NewCSRF` / `NewDefaultCSRF`：基于 Go 标准库 `net/http.CrossOriginProtection`（检查 `Sec-Fetch-Site` 与 `Origin`/`Host`，无 Cookie/Token 状态），支持 `TrustedOrigins`、`BypassPatterns` 与自定义 `ErrorHandler`，拒绝时返回 403 `*hes.Error`。
  - `NewRecoverWithConfig`：支持 `Skipper`、`OnPanic(c, err, stack)` 栈回调及 `DisableStack`（堆栈仅传给 hook 与 `c.Set(RecoverStackKey, stack)`，不暴露给客户端）；同时设置 `c.StatusCode = 500` 并记录 `WrittenBytes`。
  - `NewRateLimiter` / `NewDefaultRateLimiter` / `NewMemoryRateLimiterStore`：基于令牌桶的内存限流（支持 `IdleTTL`/`MaxKeys` 驱逐，响应注入 `X-RateLimit-*` 与 `Retry-After`）。
  - `NewSecurityHeaders` / `NewDefaultSecurityHeaders`：构造期预计算响应头切片，输出安全响应头（`X-Content-Type-Options`、`X-Frame-Options`、`Referrer-Policy`、可选 HSTS/CSP/COOP/CORP 等）。
  - `NewHealthCheck`：Kubernetes 风格 `/healthz` 存活与 `/readyz` 就绪探针（结合 `Elton.Running()` 与自定义并发 checker + 超时控制）。
  - `NewSlogLogger` / `NewDefaultSlogLogger`：基于标准库 `log/slog` 的零依赖结构化访问日志中间件（支持 `UseStatusLevel` 按状态码分级）。
- **现有中间件增强**：
  - `CORS`：**破坏性安全修复**：同时配置 `AllowOrigins: ["*"]` 与 `AllowCredentials: true`（且未指定 `AllowOriginFunc`）将在 `NewCORS` 构造期直接 **panic**，防止任意 Origin 带凭证反射漏洞；需要动态校验且携带凭证时请改用 `AllowOriginFunc` 或显式列出可信 Origin。预检响应额外补充 `Vary: Access-Control-Request-Method` / `Access-Control-Request-Headers`。
  - `Proxy`：底层迁移至 `httputil.ReverseProxy.Rewrite`（构造器不再篡改入站 `c.Request.URL.Path` / `c.Request.Host`，且当 `ProxyConfig.Host == ""` 时将上游 `Host` 置为 `target.Host` 并设置 `X-Forwarded-*`）；新增 `ProxyConfig.Stream` 与 `FlushInterval` 支持直接流式转发响应（SSE/大文件下载）并在上游建连失败时保持 `Committed=false` 向上返回 502。
  - `Renderer`：当配置了 `ViewPath` 时强制执行分隔符边界路径穿越校验（越界返回 400 `ErrRendererOutOfPath`）；新增 `RendererConfig.EnableCache` 启用模板缓存。
  - `Stats` / `Logger` / `SlogLogger` / `Compress`：统一读取 `c.WrittenBytes()` 统计响应字节数（包含流式压缩 `Pipe`、`SSE`、`WrapHandler`、`Recover` 与 `Proxy` `Stream`）；`Stats` 将 `RequestBodySize` 移至 `c.Next()` 之后采集以兼容外层挂载场景，并使用 `he.StatusOrInternal()`。
  - `Timeout`：超时前检查 `!c.Committed`，避免覆盖已提交的流式响应（SSE / 流式代理）。
  - `BodyParser`：新增 `NewBrDecoder()`、`NewZstdDecoder()`（池化 reader + 防解压炸弹上限 `Limit` 校验）及 `BodyParserConfig.Methods` 自定义方法白名单。
  - `Compress`：支持 RFC 9110 `Accept-Encoding` `q=` 权重协商（`q=0` 拒绝、通配符 `*`、按最高 q 选算法）与各压缩级别 Writer/Encoder 池化。
  - `Cache` & `LRUStore`：默认开启安全 Singleflight 并发回源合并（仅共享可缓存 `StatusHit`，对 `Set-Cookie`/`private`/`hit-for-pass`/错误/panic 绝不跨请求共享；可用 `DisableSingleflight` 关闭）；新增 `VaryHeaders` 按请求头分桶缓存；新增 `NewLRUStoreWithConfig(LRUStoreConfig{MaxBytes: ...})` 字节预算淘汰及 `Len()`/`Bytes()` 统计；`GetCacheMaxAge` 修复 RFC 9110 指令大小写不敏感匹配（如 `PRIVATE` / `NO-STORE`）。
  - `StaticServe`：内置 `EmbedFS.Exists` 句柄关闭修复，新增单段 HTTP `Range`（`206 Partial Content` / `416 Range Not Satisfiable`，多段 range 降级返回完整 `200`）、RFC 9110 `If-Range`（强 ETag 与 `Last-Modified` 校验，弱 ETag 与失配回退完整 `200`）与 `FallbackFile`（SPA History 模式兜底）。
  - `BasicAuth`：`NewDefaultBasicAuth` 改用常量时间比较 `subtle.ConstantTimeCompare` 防止时序侧信道。

### 行为变化

- **路由中间件快照**：`Handle`/`GET`/… 注册时会把**当时**的全局 `Use` 中间件与路由 handler 合并为固定链；之后再 `Use` 的中间件**不会**作用于已注册路由（请先 `Use` 再挂路由）。请求路径使用 Context 复用的 `boundNext`，避免每请求分配 Next 闭包。
- `NewConcurrentLimiter` 不再内置 `gjson` 解析请求体。Keys 中非 `:ip`/`h:`/`q:`/`p:` 前缀的字段需通过 `ConcurrentLimiterConfig.BodyValue` 自行取值；未配置时这些字段不处理（空字符串）。模块不再依赖 `github.com/tidwall/gjson`。
- **`NewGlobalConcurrentLimiter` 破坏性调整**：修复计数比较逻辑为 `value > config.Max`（`Max: N` 现在实际允许 `N` 路并发，语义与 `RouterConcurrentLimiter` 对齐，不再为 `N - 1`）；`Max == 0` 构造时直接 **panic**；错误文案改为小写 `"too many requests"`；且正式启用 `Skipper`。
- `error`、`basic_auth`、`stats`、`static_serve` 中间件改用 `errors.As` 识别 `*hes.Error`，包装过的错误也能正确解析状态码。
- `NewHTTPHeaders` 的忽略头匹配从子串匹配改为小写精确匹配，名称恰好是 `content-encoding` 等子串的自定义头（如 `Encoding`）不再被误删。
- **框架兜底关闭 reader body**：当 `c.Body` 为实现了 `io.Closer` 的 reader，且最终未通过 Pipe 流式输出（处理链出错、或被 `BodyBuffer` 覆盖）时，框架会在响应结束前自动关闭它，修复了 v1 中此路径的文件句柄泄漏窗口（如 static serve、`SendFile` 打开的文件）。

### v2 修复的 v1 缺陷

- **proxy**：并发请求共享同一个错误变量，可能导致 A 请求的代理错误被 B 请求返回（数据竞争）；错误改为通过请求级 context 传递。同时静态 Target 场景下 `ReverseProxy` 只构建一次并复用。
- **renderer**：配置了 `ViewPath` 时，仅传 `Text` 的模板会被错误地当文件渲染。
- **static_serve**：路径前缀校验按分隔符边界比较，修复同前缀兄弟目录（如 `public` 与 `publicsecret`）可被越权访问的问题。
- **tracker**：字段截断改为按 rune 边界，不再产生非法 UTF-8。
- **body_parser**：读取出错时 reader 池对象漏归还（现已移除不必要的池）。
- **cache**：`CacheResponse.Bytes` 对 `IgnoreHeaders` 的 append 存在底层数组并发写风险，改为拼接新切片。
- **cache**：命中缓存时若上游响应本身带 `Age` 头，会输出重复的 `Age`；`Age` 已加入默认忽略头。
- **cache**：`NewCacheResponse` 解码损坏/截断数据（如自定义 store 返回异常内容）时可能越界 panic，已补齐边界校验，异常数据按 fetch 处理。
- **logger**：预置格式 `LoggerTiny` 使用了不存在的 `{url}` 标签导致 URL 永远输出为空，已修正为 `{uri}`。
- **http_header**：`SetShortHeaders` 的全局字典改为 `atomic.Pointer`，消除运行期调用时的数据竞争（仍建议仅在启动期调用，短头索引会持久化进缓存数据）。
- **body_parser**：读取 body 时若存在 `Content-Length`，预分配容量上限为 `min(Content-Length, Limit)`，避免恶意过大 CL 导致内存放大；非法或非正 CL 改走 buffer 路径，不再按声明长度分配。
- **body_parser**（form urlencoded）：转 JSON 改为 `json.Marshal`，自动转义引号/反斜杠等，避免手工拼接产生非法 JSON 或字段注入。
- **proxy**：rewrite 规则改为按首个 `:` 分割（`SplitN`），replacement 可含 `:`；缺少 `:` 或 pattern 为空的规则在构造时返回错误（不再静默跳过）。

## 依赖与 Go 1.27 / JSON v2 带来的行为变化

v2 最低 Go 版本升级为 **Go 1.27**，内部 JSON 序列化全面切换至 Go 1.27 稳定的 `encoding/json/v2`（`MarshalWrite`）流式引擎；依赖 `hes v1.0.0` 与 `keygrip v1.4.0`：

- **Go `encoding/json/v2` 默认语义变化**（适用于 `Responder`、`Cache`、`BodyParser` form 转 JSON、`SSEWriter.SendJSON`）：
  - nil slice / nil map 默认分别编码为 `[]` / `{}`（而非 v1 的 `null`）。
  - 默认严格校验无效 UTF-8 与重复对象键，且错误文案调整为 `SemanticError` 格式（如 `json: cannot marshal from Go func()`）。
  - `time.Duration` 无默认编码，需通过选项显式指定格式。
  - 若旧项目需要兼容 v1 语义，可传入 `ResponderConfig{Options: []jsonv2.Options{jsonv1.DefaultOptionsV1()}}` 或自定义 `Marshal`。
- **`ResponderConfig.Stream` 原生流式 JSON 输出**：当 `Stream: true` 且未指定自定义 `Marshal` 时，`Responder` 将结构化 `c.Body` 包装为 `io.WriterTo`，由核心与压缩中间件直接通过 `jsonv2.MarshalWrite` 流式写出至响应/压缩流，无需构造中间 `BodyBuffer`。
- **非 hes 错误被包装后 `Exception=true`**：`hes.Wrap` 对普通 error 默认设置 `StatusCode=500` 与 `Exception=true`，错误文本相应带有 `exception=true` 后缀（如 recover、error、static_serve 等中间件输出）。
- **proxy 上游失败状态码 400 → 502**：旧版 `hes.NewWithError` 隐式默认 400，语义不当；现与 `httputil.ReverseProxy` 默认行为一致，返回 `502 Bad Gateway`。
- **error 中间件对未设置 `StatusCode` 的 `*hes.Error` 兜底为 500**（原会得到 0 并按 200 输出）。
- **`*hes.Error` 视为不可变**：自定义中间件若使用 `hes.Wrap(err)` 后就地修改字段，可能污染共享错误对象（无 opts 时返回链中原指针），应改用 `hes.Wrap(err, hes.WithStatus(...), hes.WithCategory(...))` 等 options 形式。
- **`hes.Error.Err` 字段更名为 `Cause`**，且不再参与 JSON 序列化。
- **`keygrip.New` 对空 keys 会 panic**：elton 内部在构建前已做空值守卫（`SignedKeys` 返回空 keys 时签名 cookie 功能不生效），直接使用 keygrip 的业务代码需自行保证 keys 非空。

## 仓库与工具链

- `go.mod`：`go 1.27`，`hes v1.0.0`、`keygrip v1.4.0`。
- CI 测试矩阵：Go stable（最新稳定版）/ 1.27，lint 仅在 stable 上执行。
