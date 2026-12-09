# Elton 

[![license](https://img.shields.io/badge/license-MIT-blue.svg)](https://github.com/vicanso/elton/blob/master/LICENSE)
[![Build Status](https://github.com/vicanso/elton/workflows/Test/badge.svg)](https://github.com/vicanso/elton/actions)

![Alt](https://repobeats.axiom.co/api/embed/4f64b99db39c6a75b6980ebb3c756244b246a718.svg "Repobeats analytics image")

Elton的实现参考了[koa](https://github.com/koajs/koa)以及[echo](https://github.com/labstack/echo)，中间件的调用为洋葱模型：请求由外至内，响应由内至外。主要特性如下：

- 处理函数（中间件）均以返回error的形式响应出错，方便使用统一的出错处理中间件将出错统一转换为对应的输出（JSON），并根据出错的类型等生成各类统计分析
- 成功响应数据直接赋值至Context.Body（any），由统一的响应中间件（基于 Go 1.27 `encoding/json/v2` 流式编码，支持 `ResponderConfig.Stream` 直写响应流）将其转换为对应的输出（JSON，XML）；亦支持 `c.SSE`、`Group.Use`、`WrapHandler`（适配标准 `http.Handler`）与 `TrustedProxies` 可信代理校验等实用能力
- 内置零分配 Radix 路由器与丰富的零额外依赖中间件（`RateLimiter`、`CSRF`、`SecurityHeaders`、`HealthCheck`、`SlogLogger` 等）
- 支持不同种类的事件，如`OnBefore`、`OnDone`、`OnError`等，方便添加各类统计行为

如何使用`elton`开发WEB后端程序，可以参考[一步一步学习如何使用elton](https://treexie.gitbook.io/elton-beginner/)

## 安装

最低要求 **Go 1.27**。

```bash
go get github.com/vicanso/elton/v2
```

从 1.x 升级请参考[2.0 迁移指南](./docs/migration-v2.md)。

## Hello, World!

下面我们来演示如何使用`elton`返回`Hello, World!`，并且添加了一些常用的中间件。

```go
package main

import (
	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {
	e := elton.New()

	// Recover + Error + RequestID + BodyParser + Fresh + ETag + Responder
	e.Use(middleware.Recommended()...)
	// 可选：e.Use(middleware.NewDefaultTimeout(5*time.Second))
	// 可选：e.Use(middleware.NewDefaultCORS())

	e.GET("/", func(c *elton.Context) error {
		c.Body = &struct {
			Message string `json:"message,omitempty"`
		}{
			"Hello, World!",
		}
		return nil
	})

	e.GET("/books/{id}", func(c *elton.Context) error {
		c.Body = &struct {
			ID string `json:"id,omitempty"`
		}{
			c.Param("id"),
		}
		return nil
	})

	e.POST("/login", func(c *elton.Context) error {
		c.SetContentTypeByExt(".json")
		c.Body = c.RequestBody
		return nil
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

```bash
go run ./examples/hello
# 或自建 main.go 后 go run .
```

之后在浏览器中打开`http://localhost:3000/`则能看到返回的`Hello, World!`。更多示例见 [`examples/`](./examples/)。

## 路由

elton每个路由可以添加多个中间件处理函数，根据路由与及HTTP请求方法指定不同的路由处理函数。而全局的中间件则可通过`Use`方法来添加。

```go
e.Use(...func(*elton.Context) error)
e.Method(path string, ...func(*elton.Context) error)
```

- `e` 为`elton`实例化对象
- `Method` 为HTTP的请求方法，如：`GET`, `PUT`, `POST`等等
- `path` 为HTTP路由路径
- `func(*elton.Context) error` 为路由处理函数（中间件），当匹配的路由被请求时，对应的处理函数则会被调用

### 路由示例

路由使用内置零分配 Radix 路由器，兼容 Go 1.22+ pattern（`{name}`、`{name...}`、`{$}` 及方法匹配），也兼容 `:name` 与末尾 `/*`，取参统一使用 `c.Param(name)`。

```go
// 带参数路由
e.GET("/users/{type}", func(c *elton.Context) error {
	c.BodyBuffer = bytes.NewBufferString(c.Param("type"))
	return nil
})

// 捕获剩余路径
e.GET("/files/{path...}", func(c *elton.Context) error {
	c.BodyBuffer = bytes.NewBufferString(c.Param("path"))
	return nil
})

// 带中间件的路由配置
e.GET("/users/me", func(c *elton.Context) error {
	c.Set("account", "tree.xie")
	return c.Next()
}, func(c *elton.Context) error {
	c.BodyBuffer = bytes.NewBufferString(elton.GetContextValue[string](c, "account"))
	return nil
})
```

## 中间件

简单方便的中间件机制，依赖各类定制的中间件，通过各类中间件的组合，方便快捷实现各类HTTP服务，简单介绍数据响应与出错处理的中间件。需要注意，elton中默认不会执行所有的中间件，每个中间件决定是否需要执行后续处理，如果需要则调用Next()函数，与gin不一样(gin默认为执行所有，若不希望执行后续的中间件，则调用Abort)。

### responder

HTTP请求响应数据时，需要将数据转换为Buffer返回，而在应用时响应数据一般为各类的struct或map等结构化数据，因此elton提供了`Body`（`any`）字段来保存这些数据，再由中间件转换为对应的字节数据。内置的 `middleware.NewDefaultResponder()` 会将 struct/map 转为 JSON 并设置 `Content-Type`，对 `string`/`[]byte` 则直接输出。

```go
package main

import (
	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
)

func main() {

	e := elton.New()
	// 对响应数据 c.Body 转换为相应的json响应
	e.Use(middleware.NewDefaultResponder())

	getSession := func(c *elton.Context) error {
		c.Set("account", "tree.xie")
		return c.Next()
	}
	e.GET("/users/me", getSession, func(c *elton.Context) (err error) {
		c.Body = &struct {
			Name string `json:"name"`
			Type string `json:"type"`
		}{
			elton.GetContextValue[string](c, "account"),
			"vip",
		}
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

### error

当请求处理失败时，直接返回error则可，elton从error中获取出错信息并输出。默认的出错处理并不适合实际应用场景，建议使用自定义出错类配合中间件，便于统一的错误处理，程序监控，下面是引入错误中间件将出错转换为json形式的响应。

```go
package main

import (
	"github.com/vicanso/elton/v2"
	"github.com/vicanso/elton/v2/middleware"
	"github.com/vicanso/hes"
)

func main() {

	e := elton.New()
	// 指定出错以json的形式返回
	e.Use(middleware.NewError(middleware.ErrorConfig{
		ResponseType: "json",
	}))

	e.GET("/", func(c *elton.Context) (err error) {
		err = &hes.Error{
			StatusCode: 400,
			Category:   "users",
			Message:    "出错啦",
		}
		return
	})

	err := e.ListenAndServe(":3000")
	if err != nil {
		panic(err)
	}
}
```

更多的中间件可以参考[middlewares](./docs/middlewares.md)

## bench

```bash
go test -run=^$ -bench=. -benchmem -benchtime=250ms -count=5 ./...
```

参考对比（Apple M4 Pro / darwin/arm64，Go 1.26.3，5 轮中位数；更多条目见 [性能测试](./docs/performances.md)）：

| Benchmark | Before (ns/op) | After (ns/op) | 加速比 | Before (B/op) | After (B/op) | 内存变化 |
|---|---:|---:|---:|---:|---:|---:|
| `BenchmarkRoutes` | 53.6 | 24.7 | 2.17x | 0 | 0 | 0.0% |
| `BenchmarkStatic` | 20057.0 | 6399.0 | 3.13x | 1456 | 1049 | -28.0% |
| `BenchmarkGitHubAPI` | 56544.0 | 16065.0 | 3.52x | 23362 | 1323 | -94.3% |
| `BenchmarkGplusAPI` | 2934.0 | 761.2 | 3.85x | 1151 | 112 | -90.3% |
| `BenchmarkParseAPI` | 4693.0 | 1302.0 | 3.60x | 1346 | 202 | -85.0% |
| `BenchmarkFresh` | 376.1 | 61.7 | 6.09x | 326 | 0 | -100.0% |
| `BenchmarkCompressGzip` | 54246.0 | 2692.0 | 20.15x | 787036 | 17738 | -97.7% |
| `BenchmarkCompressBrotli` | 68422.0 | 22464.0 | 3.05x | 685678 | 19873 | -97.1% |
| `BenchmarkCompressZstd` | 477527.0 | 7663.0 | 62.32x | 68365165 | 8288 | -100.0% |
| `BenchmarkCacheFetch` | 118569.0 | 13678.0 | 8.67x | 2202201 | 1703 | -99.9% |
| `BenchmarkCacheHit` | 578.7 | 217.7 | 2.66x | 792 | 136 | -82.8% |
| `BenchmarkNewHTTPHeaders` | 708.6 | 216.8 | 3.27x | 1136 | 240 | -78.9% |
| `BenchmarkLoggerTiny` | 181.3 | 88.3 | 2.05x | 184 | 48 | -73.9% |
| `BenchmarkE2ERecommendedGET` | 735.8 | 429.3 | 1.71x | 362 | 144 | -60.2% |
| `BenchmarkE2EFullStackCompressed` | 4390.0 | 3851.0 | 1.14x | 5324 | 181 | -96.6% |
