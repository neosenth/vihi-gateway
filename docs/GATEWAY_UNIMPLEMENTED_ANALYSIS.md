# Gateway UNIMPLEMENTED / All-Endpoints-Fail — Analysis and Fix Plan

## Executive summary

The gateway was returning errors for **all** RPC endpoints because the internal routing maps (`serviceToURL` and `proxies`) were **never stored** on the `Gateway` struct. They were built during `NewGateway()` but not included in the returned value. Every request therefore failed routing and never reached the backends.

---

## Root cause (bug)

**File:** `internal/gateway/vanguard.go`

In `NewGateway()`:

1. Local variables `serviceToURL` and `proxies` are created and filled during discovery (lines 56–57, 88–96, 111).
2. The returned `Gateway` is built **without** these two fields (lines 171–176):

```go
return &Gateway{
    httpClient:      httpClient,
    serviceNames:    allServiceNames,
    serviceDescs:    allServiceDescs,
    fileDescriptors: allFileDescs,
    // serviceToURL and proxies are MISSING — they remain nil on the struct
}, nil
```

3. In `Handler()` (lines 237, 244):

- `g.serviceToURL[serviceName]` runs on a **nil** map → `exists == false` → response is `"service not found: %s"` (404).
- Even if that were fixed, `g.proxies[backendURL]` would still be nil.

So no request is ever proxied; the handler always returns 404 for any service path. Clients that interpret “method not found” or 404 as UNIMPLEMENTED will report UNIMPLEMENTED for every call.

---

## Fix plan

### 1. Primary fix (required)

**In `internal/gateway/vanguard.go`, in `NewGateway()`:**  
Include `serviceToURL` and `proxies` when constructing the returned `Gateway`:

- Set `serviceToURL: serviceToURL` and `proxies: proxies` in the literal so the handler can route and proxy correctly.

After this change, the gateway will route by service name and forward traffic to the right backend.

### 2. Verification steps

- Start the gateway with at least one `SERVICE_URL_*` pointing at a running backend (e.g. user-service).
- Call a backend RPC through the gateway (e.g. `Register` or `Authenticate`).
- Confirm you get a normal Connect response (or a business-layer error), not “service not found” or UNIMPLEMENTED for all endpoints.
- Repeat for other services (video, feed, etc.) as they are added to `SERVICE_URL_*`.

---

## Suggestions for improvement

### 1. Circuit breaker scope

**Current:** Main applies a single circuit breaker labelled `"user-service"` around the whole mux, so all backends share one breaker.

**Suggestion:** Use either:

- One circuit breaker per backend (or per `SERVICE_URL_*`), or
- A single breaker but with a neutral name (e.g. `"gateway-backends"`) and document that it applies to all backends.

That keeps semantics clear and makes it easier to add per-backend breakers later.

### 2. Request logging / debugging

**Suggestion:** Add optional debug logging in the gateway handler when a request is routed, e.g.:

- Service name and chosen backend URL (with PII/sensitive data stripped).
- Only when a debug flag or log level is enabled.

This will make it easier to see that routing and proxying are working after the fix.

### 3. Health vs discovery

**Current:** Startup fails if no services are discovered. Liveness is effectively “process is up”.

**Suggestion:** Consider a readiness check that fails if, after discovery, `len(serviceNames)` (or `len(serviceToURL)`) is 0, so the gateway is not marked ready when it cannot route to any backend. Keep liveness simple (e.g. process alive, maybe /health).

### 4. Backend reachability checks

**Suggestion:** Optionally verify that each discovered backend is reachable (e.g. GET `/health` or a dedicated readiness RPC) during startup or readiness. If a backend is down, you can either fail readiness or log and exclude it from routing, depending on your availability requirements.

### 5. Tests

**Suggestion:** Add tests that:

- Build a `Gateway` with a small, fake discovery result and assert that `serviceToURL` and `proxies` are non-nil and used when handling a request.
- Optionally use a local test server as “backend” and assert that a request to `/package.Service/Method` is proxied to that server and returns 200 or a Connect response (not 404).

This will prevent regressions of the same bug.

### 6. Reflection and path handling

Reflection is mounted using the paths returned by `grpcreflect.NewHandlerV1` / `NewHandlerV1Alpha`. The main handler uses `extractServiceName(path)` and does not rewrite the path before proxying, so backends receive the same path they would see when called directly. No change needed for the UNIMPLEMENTED fix; only keep in mind that any future path rewriting must preserve the Connect path format `/package.Service/Method`.

---

## Summary

- **Cause:** `serviceToURL` and `proxies` were never assigned on the returned `Gateway`, so every request failed with “service not found” (and clients could report UNIMPLEMENTED).
- **Fix:** Set `serviceToURL` and `proxies` in the `Gateway` literal inside `NewGateway()`.
- **Next:** Apply the primary fix, run the verification steps, then consider the improvements above as follow-ups.
