# 2. Unmatched routes (404/405) traverse global middleware pipeline

Status: accepted

Previously, unmatched requests (404 Not Found and 405 Method Not Allowed) short-circuited directly in `ServeHTTP` without running global `e.Use(...)` middlewares or `OnBefore`/`OnDone` hooks, which broke CORS `OPTIONS` preflight requests on routes where `OPTIONS` was not explicitly registered (returning 405 before `CORS` middleware could handle them) and blinded observability middlewares (`Logger`, `Stats`, `RequestID`, `RateLimiter`, `SecurityHeaders`). We decided to run 404 and 405 responses as terminal nodes at the end of the snapshotted global `e.middlewares` chain, keeping `NotFoundHandler` and `MethodNotAllowedHandler` compatibility while executing the full `OnBefore`/`OnDone` and middleware lifecycle.

## Considered Options

- **Keep 404/405 outside global middleware**: Avoids running global middlewares on unmatched noise, but breaks `e.Use(NewDefaultCORS())` preflights and leaves 404/405 requests unlogged and unprotected by rate limiters or security headers.
- **Separate pre-route middleware hook (`UseBeforeRoute`)**: Forces users to understand and split global middlewares into two registration lists, complicating API ergonomics and README defaults.
- **Terminal 404/405 inside global `e.middlewares` (chosen)**: Makes `e.Use(...)` behave uniformly across matched routes, CORS preflights, and 404/405 responses without adding new registration concepts.

## Consequences

- `e.Use(NewDefaultCORS())` handles `OPTIONS` preflight with `204 No Content` even when only `POST`/`GET` routes are registered on a path; the `Allow` header for 405 is applied only inside the 405 terminal handler so preflight responses stay clean.
- Global middlewares must still be registered via `e.Use` before serving; the fallback 404/405 chains are updated when `e.Use` is called.
- Custom `NotFoundHandler` / `MethodNotAllowedHandler` continue to work with unchanged signatures and mark `c.Committed = true` with `404`/`405` `StatusCode` so outer logging and stats middlewares observe accurate status codes.
