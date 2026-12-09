# Elton

Elton is an onion-model Go HTTP web framework where every handler returns an `error` for centralized error conversion and populates a structured response model before framework write-out.

## Language

**Handler Chain**:
The immutable sequence of global middlewares and route handlers snapshotted at route registration time and executed in onion order via `Next`.
_Avoid_: middleware list, route stack, filter chain

**Pre-Handler**:
A request-mutating hook executed on the raw HTTP request before route lookup.
_Avoid_: pre-middleware, URL filter, pre-hook

**Skipper**:
A predicate attached to a middleware that bypasses that middleware's processing and immediately delegates to `Next`.
_Avoid_: bypass hook, filter, exclusion func

**Body**:
A handler-assigned response value—either structured data awaiting conversion by a responder or a streaming `io.Reader`.
_Avoid_: payload, raw response, entity

**BodyBuffer**:
The materialized response byte buffer visible to outward middlewares (such as ETag, Fresh, Compress, Cache, and Stats) before framework write-out.
_Avoid_: response bytes, output stream, raw buffer

**Committed**:
Response ownership state indicating output has already been written or hijacked on the underlying writer, short-circuiting remaining handlers and framework flush.
_Avoid_: sent, finished, flushed, aborted

**Hit-for-Pass**:
A cache state marking a URL's response as non-cacheable so subsequent requests bypass cache evaluation during TTL and never share responses across concurrent callers.
_Avoid_: negative cache, pass-through marker, bypass entry

**Route Pattern**:
A normalized URL path specification supporting literal segments, single-segment parameters (`{name}`), trailing catch-all wildcards (`{name...}`), and exact root (`/{$}`).
_Avoid_: URL template, path regex, route expression
