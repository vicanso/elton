---
description: 各类常用的中间件
---

# Middlewares

- [recommended](#recommended) 常用全局中间件栈（一键 `e.Use(middleware.Recommended()...)`）
- [basic auth](#basic-auth) HTTP Basic Auth，默认构造使用常量时间比较，建议只用于内部管理系统
- [body parser](#body-parser) 请求数据解析，支持 `json` / `form` 与 `gzip` / `br` / `zstd` 解压及自定义 `Methods`
- [cache](#cache) HTTP 缓存，基于 `Cache-Control`，支持安全 Singleflight、VaryHeaders 与字节预算 LRUStore
- [compress](#compress) 响应压缩；支持 RFC 9110 `Accept-Encoding` `q=` 权重协商与 gzip / brotli / zstd 池化压缩
- [cors](#cors) 跨域（含预检短路）
- [csrf](#csrf) 跨站请求伪造防护（基于标准库 `http.CrossOriginProtection`）
- [global concurrent limiter](#global-concurrent-limiter) 全局在途请求数限制
- [concurrent limiter](#concurrent-limiter) 按 IP/头/query/body 等维度限制并发，防重复提交
- [error handler](#error-handler) 将处理函数返回的 `error` 转为 HTTP 状态码与响应体（内置支持 [hes.Error](https://github.com/vicanso/hes)）
- [etag](#etag) 生成响应 ETag
- [fresh](#fresh) 判断是否可返回 304 Not Modified
- [health check](#health-check) `/healthz` 存活与 `/readyz` 就绪探针
- [json picker](https://github.com/vicanso/elton-json-picker)（外部）从响应 JSON 中筛选字段
- [jwt](https://github.com/vicanso/elton-jwt)（外部）JWT 中间件
- [logger](#logger) 请求日志，可从请求/响应头取值
- [proxy](#proxy) 反向代理
- [rate limiter](#rate-limiter) 令牌桶限流中间件（含 `X-RateLimit-*` 与 `Retry-After`）
- [recover](#recover) 捕获 panic，避免进程崩溃
- [renderer](#renderer) 模板渲染为 HTML
- [request id](#request-id) 请求 ID（透传或生成，写入响应头与 context）
- [responder](#responder) 将 `Context.Body`（`any`）转为 JSON 等并写入 `BodyBuffer`；XML 等可自定义 marshal
- [response-size-limiter](#response-size-limiter) 限制响应体最大长度
- [router-concurrent-limiter](#router-concurrent-limiter) 按路由限制并发
- [security headers](#security-headers) 安全响应头（CSP/HSTS/XFO/ReferrerPolicy 等）
- [session](https://github.com/vicanso/elton-session)（外部）Session，默认可存内存，可自定义存 redis 等
- [slog logger](#slog-logger) 基于标准库 `log/slog` 的结构化访问日志
- [stats](#stats) 请求统计（耗时、状态码、响应长度等）
- [static serve](#static-serve) 静态文件；支持 OS 目录、`embed.FS`、单段 HTTP `Range`（206/416）、`If-Range`、`FallbackFile`（SPA）、自实现 `StaticFile` / encoding FS
- [timeout](#timeout) 请求处理截止时间（依赖 `c.Context()` 协作取消）
- [tracker](#tracker) 提交类接口跟踪日志（Query/Params/Body，支持字段脱敏）

## recommended

JSON API 常用全局栈，等价于 README Hello World 中的中间件组合，并加上 RequestID：

`Recover → Error → RequestID → BodyParser → Fresh → ETag → Responder`

```go
e := elton.New()
// 注意：由于洋葱模型在 c.Next() 返回后向外执行，Compress 必须注册在 Recommended() 之前，
// 才能压缩 Responder 生成的 BodyBuffer / WriterTo 流式输出。
e.Use(middleware.NewDefaultCompress())
e.Use(middleware.Recommended()...)
// 按需再加：CORS、CSRF、Timeout、Logger
e.Use(middleware.NewDefaultTimeout(5 * time.Second))
e.Use(middleware.NewDefaultCORS())
```

完整示例见仓库 [`examples/`](../examples/)。

## basic auth

HTTP basic auth中间件，提供简单的认证方式，建议只用于内部管理系统。

**Example**
```go
package main

import (
	"bytes"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
	"github.com/vicanso/hes"
)

func main() {
	e := elton.New()

	e.Use(middleware.NewBasicAuth(middleware.BasicAuthConfig{
		Validate: func(account, pwd string, c *elton.Context) (bool, error) {
			if account == "tree.xie" && pwd == "password" {
				return true, nil
			}
			if account == "n" {
				return false, hes.New("account is invalid")
			}
			return false, nil
		},
	}))

	e.GET("/", func(c *elton.Context) (err error) {
		c.BodyBuffer = bytes.NewBufferString("hello world")
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## body parser

解析HTTP请求接收到的数据，支持`json`与`form`的提交，可以根据应用场景增加各类Decoder以支持更多的数据类型，如提交数据的`gzip`解压等。


### NewDefaultBodyParser

创建一个默认的body parser中间件，它包括`gzip`与`json`的处理。首先根据提交数据的`Content-Encoding`是否为`gzip`，如果是则先解压，再判断数据是否`json`。

```go
e.Use(middleware.NewDefaultBodyParser())
```

### NewGzipDecoder / NewBrDecoder / NewZstdDecoder

创建请求体解压 decoder（支持搭配 `BodyParserConfig.Limit` 限制解压后最大字节数，超出返回 413），亦可通过 `BodyParserConfig.Methods` 自定义允许解析体数据的 HTTP 方法（默认为 `POST`/`PUT`/`PATCH`）：

```go
conf := middleware.BodyParserConfig{
	Limit:   100 * 1024,
	Methods: []string{"POST", "PUT", "PATCH", "DELETE"},
}
conf.AddDecoder(middleware.NewGzipDecoder())
conf.AddDecoder(middleware.NewBrDecoder())
conf.AddDecoder(middleware.NewZstdDecoder())
conf.AddDecoder(middleware.NewJSONDecoder())
e.Use(middleware.NewBodyParser(conf))
```

### NewJSONDecoder

创建一个json数据的decoder

```go
conf := middleware.BodyParserConfig{}
conf.AddDecoder(middleware.NewJSONDecoder())
e.Use(middleware.NewBodyParser(conf))
```

### NewFormURLEncodedDecoder

创建一个form数据的decoder(不建议使用)

```go
conf := middleware.BodyParserConfig{
	ContentTypeValidate: middleware.DefaultJSONAndFormContentTypeValidate
}
conf.AddDecoder(middleware.NewFormURLEncodedDecoder())
e.Use(middleware.NewBodyParser(conf))
```

**Example**
```go
package main

import (
	"bytes"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	e.Use(middleware.NewDefaultBodyParser())

	e.POST("/user/login", func(c *elton.Context) (err error) {
		c.BodyBuffer = bytes.NewBuffer(c.RequestBody)
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## cache

缓存中间件，对于`GET`与`HEAD`的请求，根据其`Cache-Control`判断是否可缓存，若可缓存则将数据缓存至store中，下次相同的请求直接从缓存中读取。缓存数据可指定数据压缩后缓存，并响应时根据客户端自动返回压缩或未压缩数据。需要注意当前基本所有浏览器均支持br压缩，但是浏览器只在https模式下才会设置支持br，因此服务仅运行在http上，则建议使用gzip压缩。

- 请求的缓存key默认为 `Method` + `RequestURI`（可通过 `CacheConfig.VaryHeaders` 追加请求头分桶，如 `[]string{"Accept-Language"}`）
- **安全 Singleflight**：默认启用并发回源合并（同一缓存 key 并发 miss 时仅首个请求回源；**仅**可缓存的 `StatusHit` 会共享给等待者，遇到 `private`/`Set-Cookie`/`hit-for-pass`/回源错误或 panic 时等待者各自独立处理；可通过 `CacheConfig.DisableSingleflight = true` 关闭）
- **字节预算 LRUStore**：除 `NewLRUStore` / `NewPeekLRUStore` 外，新增 `NewLRUStoreWithConfig(LRUStoreConfig{MaxEntries: 1024, MaxBytes: 64 << 20, UsePeek: true})`，支持通过 `Len()` 与 `Bytes()` 查询当前条目数和总字节数
- `fetch`状态则表示无缓存时的请求，获取响应数据后判断是否可缓存，如果可缓存则设置缓存数据(状态:hit,数据:响应头及响应数据)，不可缓存则设置缓存数据(状态:hit-for-pass,数据:空)
- `hit-for-pass`状态表示该请求有相应缓存，但该缓存表示该请求不可读取缓存
- `hit`状态表示该请求有相应缓存，则缓存数据可用，直接使用缓存返回客户端
- 如果有设置压缩，缓存数据若符合压缩条件则压缩后缓存，若不符合，则缓存原始数据。响应时需要客户端是否可接受压缩数据，若可以则直接返回压缩数据，若不可以则解压后返回


**Example**
```go
package main

import (
	"bytes"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()
	// 使用redis实现的store
	e.Use(middleware.NewDefaultCache(redisStore))

	e.GET("/", func(c *elton.Context) (err error) {
		c.CacheMaxAge(time.Minute)
		c.BodyBuffer = bytes.NewBuffer(c.RequestBody)
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## compress

响应压缩中间件，可按 `Content-Type`、体长度与客户端 `Accept-Encoding`（严格遵循 RFC 9110 `q=` 权重、`q=0` 拒绝与 `*` 通配符）选择最高权重算法。

- **内置**：`NewGzipCompressor()`、`NewBrCompressor()`、`NewZstdCompressor()`（按压缩级别池化 Writer/Encoder）
- **默认**：`NewDefaultCompress()` 仅启用 gzip；多算法请用 `NewCompressConfig(...)` / `NewCompress`
- **注册顺序（重要）**：在洋葱模型中，响应中间件向外展开执行，`NewCompress` **必须**放在 `NewResponder`（以及 `Recommended()`）**之前**，`Next()` 返回时才能拿到已序列化好的 `BodyBuffer` 或 `io.WriterTo` 进行压缩；若放在 `Recommended()` 之后，`Compress` 会先执行且 `BodyBuffer` 尚未生成。
- **扩展**：实现 `Compressor` 接口即可接入 snappy、lz4 等，见 [自定义压缩](./custom_compress.md)

### Compressor

自定义压缩需实现：

- `Accept`：是否对当前请求/体长启用该编码
- `Compress`：缓冲数据压缩（可选 level 参数）
- `Pipe`：流式 `Body`（`io.Reader`）压缩写出

**Example**
```go
package main

import (
	"bytes"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {

	e := elton.New()

	// 同时启用 gzip / br / zstd（按 Accept-Encoding 协商）
	e.Use(middleware.NewCompress(middleware.NewCompressConfig(
		middleware.NewGzipCompressor(),
		middleware.NewBrCompressor(),
		middleware.NewZstdCompressor(),
	)))

	e.Use(middleware.NewDefaultResponder())

	e.GET("/", func(c *elton.Context) error {
		b := new(bytes.Buffer)
		for i := 0; i < 1000; i++ {
			b.WriteString("Hello, World!")
		}
		c.Body = &struct {
			Message string
		}{
			b.String(),
		}
		return nil
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```


## global concurrent limiter

全局在途请求数限制，用于保护进程不被瞬时流量打满。

**Max 语义（v2 已修正）**：在途计数 `Add(1)` 之后若 `value > Max` 则拒绝，配置 `Max: N` 即允许最多 `N` 路并发在途请求（与 `RouterConcurrentLimiter` 对齐）；`Max == 0` 构造时 panic。

**Example**
```go
package main

import (
	"bytes"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {

	e := elton.New()
	e.Use(middleware.NewGlobalConcurrentLimiter(middleware.GlobalConcurrentLimiterConfig{
		// 允许最多 1000 个请求同时在途处理
		Max: 1000,
	}))

	e.POST("/login", func(c *elton.Context) (err error) {
		time.Sleep(3 * time.Second)
		c.BodyBuffer = bytes.NewBufferString("hello world")
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## concurrent limiter

并发请求限制，可以通过指定请求的参数，如IP、query的字段或者body等获取，限制同时并发性的提交请求，主要用于避免相同的请求多次提交。指定的Key分为以下几种：

- `:ip` 客户的RealIP
- `h:key` 从HTTP请求头中获取key的值
- `q:key` 从HTTP的query中获取key的值
- `p:key` 从路由的params中获取key的值
- 其它字段通过 `BodyValue` 回调从请求体取值；未配置 `BodyValue` 时不处理（空字符串）

**Example**
```go
package main

import (
	"bytes"
	"encoding/json"
	"sync"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {

	e := elton.New()
	m := new(sync.Map)
	limit := middleware.NewConcurrentLimiter(middleware.ConcurrentLimiterConfig{
		Keys: []string{
			":ip",
			"h:X-Token",
			"q:type",
			"p:id",
			"account",
		},
		// Keys 中非 :ip/h:/q:/p: 前缀的字段通过 BodyValue 取值；未配置则不处理
		BodyValue: func(c *elton.Context, name string) string {
			var data map[string]string
			_ = json.Unmarshal(c.RequestBody, &data)
			return data[name]
		},
		Lock: func(key string, c *elton.Context) (success bool, unlock func(), err error) {
			_, loaded := m.LoadOrStore(key, true)
			// the key not exists
			if !loaded {
				success = true
				unlock = func() {
					m.Delete(key)
				}
			}
			return
		},
	})

	e.POST("/login", limit, func(c *elton.Context) (err error) {
		time.Sleep(3 * time.Second)
		c.BodyBuffer = bytes.NewBufferString("hello world")
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## error handler

出错转换处理，用于将出错转换为json或text出错响应，建议在业务逻辑中使用自定义的出错类型，使用出错中间件将相应的出错信息转换输出，可方便的汇总统计非自定义的出错类型，便于系统的优化。

**Example**
```go
package main

import (
	"errors"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {

	e := elton.New()
	e.Use(middleware.NewDefaultError())

	e.GET("/", func(c *elton.Context) (err error) {
		err = errors.New("abcd")
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## etag

根据响应数据生成HTTP响应头的ETag，需要从BodyBuffer中生成，因此需要先通过Responder中间件将响应转换为Buffer或直接设置BodyBuffer。

**Example**
```go
package main

import (
	"bytes"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {

	e := elton.New()
	e.Use(middleware.NewDefaultETag())

	e.GET("/", func(c *elton.Context) (err error) {
		c.BodyBuffer = bytes.NewBufferString("abcd")
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## fresh

根据HTTP请求头与响应头判断是否未修改(304 Not Modified)。

**Example**
```go
package main

import (
	"bytes"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {

	e := elton.New()
	e.Use(middleware.NewDefaultFresh())
	e.Use(middleware.NewDefaultETag())

	e.GET("/", func(c *elton.Context) (err error) {
		c.BodyBuffer = bytes.NewBufferString("abcd")
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## logger

Logger中间件，支持从请求头、响应头等获取信息，日志中标签以{}标记，支持的标签如下：

- `host` 请求的host
- `method` 请求的method
- `path` 请求的path
- `proto` 请求的协议类型
- `query` 请求的raw query
- `remote` 请求的remote addr
- `real-ip` 客户的真实IP
- `client-ip` 客户的IP，与real-ip的区别是会判断IP是否公网IP
- `scheme` HTTP或者HTTPS
- `uri` 请求的完整地址
- `referer` 请求的referer
- `userAgent` 请求的user agent
- `when` 当前时间RFC1123带时区的格式化
- `when-iso` 当前时间RFC3339的格式化
- `when-utc-iso` 当前UTC时间的ISO格式化
- `when-unix` 当前时间的unix时间戳(秒)
- `when-iso-ms` 当前时间RFC3339的格式化(毫秒)
- `when-utc-iso-ms` 当前UTC时间的ISO格式化(毫秒)
- `size` 响应数据长度(字节)
- `size-human` 响应数据长度，格式化为KB/MB(以1024换算)
- `status` 状态码
- `latency` 响应时间
- `latency-ms` 响应时间(毫秒)
- `~cookie` 表示获取cookie的值，必须以~开头，后面的表示cookie的key
- `payload-size` 提交数据长度(字节)
- `payload-size-human` 提交数据长度，格式化为KB/MB(以1024换算)
- `>header` 表示获取请求头的值，必须以>开头，后面表示header的key
- `<header` 表示获取响应头的值，必须以<开头，后面表示header的key
- `:key` 获取获取context设置的值，必须以:开头，后面表示对应的key，需要注意，设置至context中的值必须为string
- `$key` 从ENV中获取该key对应的值，必须以$开头，后面表示对应的key


预定义了四种格式化模板(建议使用时自定义日志模板)：
- `LoggerCombined`: `{remote} {when-iso} "{method} {uri} {proto}" {status} {size-human} "{referer}" "{userAgent}"`
- `LoggerCommon`: `{remote} {when-iso} "{method} {uri} {proto}" {status} {size-human}`
- `LoggerShort`: `{remote} {method} {uri} {proto} {status} {size-human} - {latency-ms} ms`
- `LoggerTiny`: `{method} {uri} {status} {size-human} - {latency-ms} ms`

**Example**
```go
package main

import (
	"fmt"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	// panic处理
	e.Use(middleware.NewRecover())
	e.Use(middleware.NewLogger(middleware.LoggerConfig{
		Format: middleware.LoggerCombined,
		OnLog: func(str string, _ *elton.Context) {
			fmt.Println(str)
		},
	}))

	// 响应数据转换为json
	e.Use(middleware.NewDefaultResponder())

	e.GET("/", func(c *elton.Context) error {
		c.Body = &struct {
			Message string `json:"message,omitempty"`
		}{
			"Hello, World!",
		}
		return nil
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## proxy

Proxy中间件，基于标准库 `httputil.ReverseProxy.Rewrite` 实现，可将指定请求转发至下游服务并支持路径重写与真流式转发。

- `ProxyConfig.Stream: true` + `FlushInterval`：直接将上游响应（SSE、Chunked 流、大文件下载）流式写出至客户端并实时统计 `WrittenBytes`；上游建连失败时保持 `Committed=false` 并按 502 错误向上传递。
- `ProxyConfig.Host`：为空时默认使用 `Target.Host`，并在 `X-Forwarded-*` 中保留原始客户端信息；请求重写仅作用于出站副本，不修改原始 `c.Request`。

**Example**
```go
package main

import (
	"net/url"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	target, _ := url.Parse("https://www.baidu.com")

	e.GET("/*", middleware.NewProxy(middleware.ProxyConfig{
		// proxy done will call this function
		Done: func(c *elton.Context) {

		},
		// http request url rewrite
		Rewrites: []string{
			"/api/*:/$1",
		},
		Target: target,
		// change the request host
		Host: "www.baidu.com",
		// 如需转发 SSE 或流式响应可开启：
		// Stream:        true,
		// FlushInterval: -1,
	}))

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## recover

Recover中间件，用于捕获各种panic异常，避免程序异常退出，同步写入 `c.StatusCode = 500` 与 `WrittenBytes` 以便外层日志与统计中间件准确记录。可使用 `NewRecoverWithConfig` 配置 `OnPanic` 回调获取堆栈并发送告警（堆栈不会直接返回给 HTTP 客户端）。

**Example**
```go
package main

import (
	"errors"
	"log"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	e.Use(middleware.NewRecoverWithConfig(middleware.RecoverConfig{
		OnPanic: func(c *elton.Context, err error, stack []byte) {
			log.Printf("panic recovered: %v\n%s", err, stack)
		},
	}))

	e.GET("/", func(c *elton.Context) (err error) {
		panic(errors.New("abcd"))
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## renderer

模板渲染中间件，用于将各类模板渲染为html输出，默认支持`html`与`tmpl`两种后续文件使用`html/template`模块来渲染。配置 `ViewPath` 时会校验模板路径边界（防路径穿越），`EnableCache: true` 可开启模板解析缓存。

```go
package main

import (
	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	e.Use(middleware.NewRenderer(middleware.RendererConfig{
		ViewPath:    "./views",
		EnableCache: true,
	}))

	e.GET("/", func(c *elton.Context) (err error) {
		c.Body = middleware.RenderData{
			File: "index.html",
		}
		return nil
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## responder

用于将Body转换为对应的字节数据或流式写出，并设置响应头。默认使用 Go 1.27 `encoding/json/v2` 流式编码（`MarshalWrite`）将 struct/map 转换为 json，对于不同的应用也可指定 `Options`、`Stream`、`Marshal` 与 `ContentType` 来实现自定义响应。

- `ResponderConfig.Options` 自定义 `encoding/json/v2` / `encoding/json/jsontext` 选项切片（如 `jsontext.WithIndent("  ")`、`jsonv2.Deterministic(true)`）
- `ResponderConfig.Stream` 设为 `true` 时（且未自定义 `Marshal`）以 `io.WriterTo` 直接向响应流或外层压缩流 `MarshalWrite`，免分配中间 `BodyBuffer`
- `ResponderConfig.Marshal` 自定义的Marshal函数，设置后覆盖默认 `json/v2` 编码
- `ResponderConfig.ContentType` 自定义的ContentType，默认为`application/json; charset=utf-8`

**Example**
```go
package main

import (
	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	e.Use(middleware.NewDefaultResponder())

	// {"name":"tree.xie","id":123}
	e.GET("/", func(c *elton.Context) (err error) {
		c.Body = &struct {
			Name string `json:"name"`
			ID   int    `json:"id"`
		}{
			"tree.xie",
			123,
		}
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## response size limiter

响应长度限制中间件，可以限制响应数据的长度，避免返回过大的数据导致网络占用过大。此中间件主要用于避免一些非法调用等导致查询过多数据。

**Example**
```go
package main

import (
	"bytes"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	e.Use(middleware.NewResponseSizeLimiter(middleware.ResponseSizeLimiterConfig{
		// 1MB
		MaxSize: 1024 * 1024,
	}))

	e.GET("/users/me", func(c *elton.Context) (err error) {
		time.Sleep(time.Second)
		c.BodyBuffer = bytes.NewBufferString(`{
			"account": "tree",
			"name": "tree.xie"
		}`)
		return nil
	})
	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## router concurrent limiter

按路由限制并发，避免单接口打满进程。本地实现请用 `NewLocalRouterConcurrencyLimiter`（v2 已重命名，原 `NewLocalLimiter` / `NewRCL` 见 [迁移指南](./migration-v2.md)）。

**Example**
```go
package main

import (
	"bytes"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	e.Use(middleware.NewRouterConcurrentLimiter(middleware.RouterConcurrentLimiterConfig{
		Limiter: middleware.NewLocalRouterConcurrencyLimiter(map[string]uint32{
			"GET /users/me": 2,
		}),
	}))

	e.GET("/users/me", func(c *elton.Context) (err error) {
		time.Sleep(time.Second)
		c.BodyBuffer = bytes.NewBufferString(`{
			"account": "tree",
			"name": "tree.xie"
		}`)
		return nil
	})
	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## stats

HTTP请求的统计中间件，可以根据此中间件将http请求的各类统计信息写入至统计数据库，如：influxdb等，方便根据统计来优化性能以及监控。

**Example**
```go
package main

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	e.Use(middleware.NewStats(middleware.StatsConfig{
		OnStats: func(info *middleware.StatsInfo, _ *elton.Context) {
			buf, _ := json.Marshal(info)
			fmt.Println(string(buf))
		},
	}))

	e.GET("/", func(c *elton.Context) (err error) {
		c.BodyBuffer = bytes.NewBufferString("abcd")
		return
	})
	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

## static serve

静态文件中间件。常见用法：

- **OS 目录**：`middleware.NewFSStaticServe(config)`（v2 语义名；内部使用 `middleware.FS`，根目录为 `config.Path`）
- **embed**：`middleware.NewEmbedStaticServe(embedFS, config)`
- **自实现**：实现 `StaticFile`（`Exists` / `Get` / `Stat` / `NewReader` 返回 `io.ReadCloser`），再 `NewStaticServe`
- **预压缩资源**：`NewEncodingStaticServe`，按 Accept-Encoding 选择编码 FS

**Example（目录）**
```go
package main

import (
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	e.GET("/*", middleware.NewFSStaticServe(middleware.StaticServeConfig{
		Path: "/tmp",
		// 客户端缓存一年
		MaxAge: 365 * 24 * time.Hour,
		// 缓存服务器缓存一个小时
		SMaxAge:             time.Hour,
		DenyQueryString:     true,
		DisableLastModified: true,
		// 无 Stat 的后端可开强 ETag
		EnableStrongETag: true,
	}))

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

**Example（go:embed）**
```go
package main

import (
	"embed"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

//go:embed assets/*
var assets embed.FS

func main() {
	e := elton.New()

	e.GET("/static/*", middleware.NewEmbedStaticServe(assets, middleware.StaticServeConfig{
		// embed 内子路径，按实际调整；也可留空表示根
		Path:            "assets",
		MaxAge:          365 * 24 * time.Hour,
		SMaxAge:         time.Hour,
		DenyQueryString: true,
	}))

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

自定义存储（对象存储等）实现 `StaticFile` 即可：`NewReader` 须返回 `io.ReadCloser`（内存数据可用 `io.NopCloser`），关闭由框架统一负责。

- **HTTP Range / If-Range 支持**：非预压缩文件的 `GET`/`HEAD` 请求自动支持单段 `Range`（`bytes=start-end`、`bytes=start-`、`bytes=-suffix`），返回 `206 Partial Content` 或越界 `416 Range Not Satisfiable`（多段 range 降级返回完整 `200`）；同时遵循 RFC 9110 §13.1.5 `If-Range` 校验强 ETag 与 `Last-Modified`（弱 ETag 或失配自动降级完整 `200`）。
- **SPA FallbackFile**：配置 `FallbackFile: "index.html"` 时，未命中静态资源文件自动回退返回指定入口文件（构造期校验不得越过 `Path`）。

## tracker

用于在客户提交类的请求添加跟踪日志，可输出query、body以及params等信息，并可设置正则匹配将关键数据加*处理。

**Example**
```go
package main

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	loginTracker := middleware.NewTracker(middleware.TrackerConfig{
		OnTrack: func(info *middleware.TrackerInfo, _ *elton.Context) {
			buf, _ := json.Marshal(info)
			fmt.Println(string(buf))
		},
	})

	e.Use(func(c *elton.Context) error {
		c.RequestBody = []byte(`{
			"account": "tree.xie",
			"password": "123456"
		}`)
		return c.Next()
	})

	e.POST("/user/login", loginTracker, func(c *elton.Context) (err error) {
		c.SetHeader(elton.HeaderContentType, elton.MIMEApplicationJSON)
		c.BodyBuffer = bytes.NewBuffer(c.RequestBody)
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```
## cors

跨域中间件。预检（`OPTIONS` + `Access-Control-Request-Method`）会设置 CORS 头（含 `Vary`）并 `204` 短路，不调用后续中间件。注意：基于安全规范，`AllowOrigins: []string{"*"}` 与 `AllowCredentials: true` 不能同时使用（否则 `NewCORS` 将直接 panic），需要携带凭证并动态放行请使用 `AllowOriginFunc`。

**Example**
```go
e.Use(middleware.NewCORS(middleware.CORSConfig{
	AllowOrigins:     []string{"https://app.example"},
	AllowCredentials: true,
	MaxAge:           time.Hour,
	ExposeHeaders:    []string{middleware.HeaderXRequestID},
}))
// 或任意 origin（无 credentials）：middleware.NewDefaultCORS()
```

## csrf

跨站请求伪造防护中间件，基于 Go 标准库 `net/http.CrossOriginProtection`（利用现代浏览器 `Sec-Fetch-Site` 与 `Origin`/`Host` 一致性校验保护非安全方法，无需额外 Cookie/Token）。校验失败默认返回 403 `*hes.Error`（category 为 `"elton-csrf"`）。

**Example**
```go
e.Use(middleware.NewCSRF(middleware.CSRFConfig{
	TrustedOrigins: []string{"https://console.example.com"},
	BypassPatterns: []string{"/webhooks/"},
}))
// 或默认规则：e.Use(middleware.NewDefaultCSRF())
```

## timeout

为请求 context 设置 deadline。业务与下游客户端应使用 `c.Context()`；超时后返回 504（`ErrRequestTimeout`）。**不会**强制中断已在运行的非协作代码。

**Example**
```go
e.Use(middleware.NewDefaultTimeout(5 * time.Second))
// 或 NewTimeout(middleware.TimeoutConfig{Timeout: 3 * time.Second})
```

## request id

确保每个请求有 ID：优先使用请求头 `X-Request-Id`（可配置），否则生成 16 字节 hex；写入 context（`middleware.GetRequestID`）、响应头，并在 `c.ID` 为空时填充。

**Example**
```go
e.Use(middleware.NewDefaultRequestID())
// logger 中可用 {>X-Request-Id} 或 {:requestId}
```

## rate limiter

基于令牌桶的限流中间件（默认使用内存 `MemoryRateLimiterStore`，支持空闲 TTL 与最大 key 上限驱逐），自动输出 `X-RateLimit-Limit`、`X-RateLimit-Remaining`、`X-RateLimit-Reset`，超限时返回 `429 Too Many Requests` 并设置 `Retry-After`。

```go
// 每秒补充 20 个令牌、突发容量 40，默认按 ClientIP 限流
e.Use(middleware.NewDefaultRateLimiter(20, 40))
```

## security headers

在构造期预计算常见安全响应头切片（零分配写入）：默认启用 `X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: strict-origin-when-cross-origin`（设为 `"-"` 可显式禁用），可选配置 HSTS、CSP、Permissions-Policy、COOP、CORP 等。

```go
e.Use(middleware.NewDefaultSecurityHeaders())
```

## health check

提供 `/healthz`（存活）与 `/readyz`（就绪，联动 `Elton.Running()` 与自定义并发 checker + 超时控制）探针：

```go
e.Use(middleware.NewHealthCheck(middleware.HealthCheckConfig{
	Timeout: 2 * time.Second,
	Checkers: map[string]middleware.HealthChecker{
		"db": func(ctx context.Context) error { return db.PingContext(ctx) },
	},
}))
```

## slog logger

基于 Go 标准库 `log/slog` 的零依赖结构化访问日志中间件：

```go
e.Use(middleware.NewSlogLogger(middleware.SlogLoggerConfig{
	UseStatusLevel: true, // 5xx->Error, 4xx->Warn, 其余->Info
}))
```
