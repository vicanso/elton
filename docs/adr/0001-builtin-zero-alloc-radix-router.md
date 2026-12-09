# 1. Built-in zero-allocation Radix router over net/http.ServeMux

Status: accepted

In Elton v2.0.0 we migrated routing to Go 1.22+ `net/http.ServeMux`, which simplified registration but introduced unavoidable per-request heap allocations inside `routingNode.matchPath`, `path.Clean`, and `url.escape` as well as `edgeWriter` response wrapping—causing multi-route dynamic benchmarks (`GitHubAPI`) to regress to ~56 µs/op and ~23 KB/op. We decided to replace `net/http.ServeMux` and `edgeWriter` with an internal zero-allocation segment-aware Radix router that preserves v2 Route Patterns (`{name}`, `{name...}`, `{$}`, `:name`, `/*`), `GET`-to-`HEAD` fallback, `405 Allow` headers, and subtree trailing-slash `301` redirects, while populating pooled `c.Params` without calling `http.Request.SetPathValue`.

## Considered Options

- **Keep `net/http.ServeMux` unmodified**: Zero routing code to maintain, but standard-library internal path matching and `PathValue` storage prevent reaching sub-microsecond / zero-allocation dynamic routing.
- **Hybrid static map + `ServeMux` fallback**: Accelerates literal paths only; parameterized REST APIs still pay full `ServeMux` allocation and cleaning penalties.
- **Built-in zero-allocation Radix router (chosen)**: Splits exact literal routes into per-method O(1) maps and parameterized/catch-all routes into a backtracking segment radix tree, writing directly to pooled `RouteParams`.

## Consequences

- Multi-route benchmarks drop dynamic matching allocations to zero and eliminate `edgeWriter` indirection, passing native `http.Flusher` / `http.Hijacker` / `http.ResponseController` straight through `Context.Response`.
- Route parameters are read via `c.Param(name)` / `c.Params`; `c.Request.PathValue(name)` is no longer populated by the router (to avoid `http.Request` internal map allocations on every parameterized request).
- Subtree trailing-slash redirects return `301 Moved Permanently` consistently across Go versions rather than varying between `301` (Go ≤ 1.25) and `307` (Go 1.26+).
