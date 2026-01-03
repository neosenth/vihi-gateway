# Gateway Setup and Testing Guide

## Quick Start

### 1. Prerequisites

- **Backend services must have HTTP/2 (h2c) support** for reflection to work
- **Redis** running (for rate limiting)
- **Backend services** running with reflection enabled

### 2. Configure Gateway

```bash
cd vihi-gateway
cp env.example .env
# Edit .env with your service URLs
```

Minimum required in `.env`:
```bash
SERVICE_URL_USER=localhost:8081
```

### 3. Start Gateway

```bash
go run cmd/server/main.go
```

The gateway will:
- Automatically load `.env` file
- Discover all services from `SERVICE_URL_*` variables
- Start on port 8080 (or configured PORT)

## Testing

### Basic Health Check

```bash
curl http://localhost:8080/health
# Expected: OK
```

### Test Public Endpoint (No Auth Required)

```bash
curl -X POST http://localhost:8080/user.v1.UserService/Authenticate \
  -H "Content-Type: application/json" \
  -H "Connect-Protocol-Version: 1" \
  -d '{"email":"test@test.com","password":"test123"}'
```

**Expected**: HTTP 200 or 400 (not 401) - should bypass gateway authentication

### Test Protected Endpoint (Auth Required)

```bash
curl -X POST http://localhost:8080/user.v1.UserService/GetUser \
  -H "Content-Type: application/json" \
  -H "Connect-Protocol-Version: 1" \
  -d '{"id":"user-id"}'
```

**Expected**: HTTP 401 with "missing authorization header" - correctly requires authentication

### Test with Authentication

```bash
# First, get a token
TOKEN=$(curl -s -X POST http://localhost:8080/user.v1.UserService/Authenticate \
  -H "Content-Type: application/json" \
  -H "Connect-Protocol-Version: 1" \
  -d '{"email":"user@example.com","password":"password"}' | jq -r '.accessToken')

# Then use it
curl -X POST http://localhost:8080/user.v1.UserService/GetUser \
  -H "Content-Type: application/json" \
  -H "Connect-Protocol-Version: 1" \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"id":"user-id"}'
```

## Adding New Services

### Step 1: Ensure Service Has Reflection Enabled

In your service's `main.go`, add:

```go
import (
    "golang.org/x/net/http2"
    "golang.org/x/net/http2/h2c"
    "connectrpc.com/grpcreflect"
)

// In main():
if cfg.EnableReflection {
    reflector := grpcreflect.NewStaticReflector(
        yourv1connect.YourServiceName,
    )
    mux.Handle(grpcreflect.NewHandlerV1(reflector))
    mux.Handle(grpcreflect.NewHandlerV1Alpha(reflector))
}

// Wrap handler with h2c
h = h2c.NewHandler(h, &http2.Server{})
```

### Step 2: Add Environment Variable

In gateway's `.env`:
```bash
SERVICE_URL_VIDEO=localhost:8082
SERVICE_URL_FEED=localhost:8084
```

### Step 3: Restart Gateway

The gateway will automatically discover and proxy the new service!

## Verification Checklist

- [ ] Gateway starts without errors
- [ ] Service discovery logs show discovered services
- [ ] Health endpoint returns OK
- [ ] Public endpoints (Authenticate, CreateUser) work without auth
- [ ] Protected endpoints (GetUser) require authentication
- [ ] Rate limiting headers present in responses
- [ ] Multiple services can be added via environment variables

## Troubleshooting

### "no service URLs configured"
- Check `.env` file exists
- Verify at least one `SERVICE_URL_*` variable is set
- Ensure no typos in variable names

### "HTTP Version Not Supported" (505)
- Backend service needs h2c support
- See Prerequisites section above
- Restart backend service after adding h2c

### "no services discovered"
- Verify backend has `ENABLE_REFLECTION=true`
- Check backend service is running
- Verify backend has h2c handler configured
- Check network connectivity to backend

### Public endpoints still require auth
- Verify endpoint path matches exactly in `PublicEndpoints` config
- Check path format (should start with `/`)
- Restart gateway after config changes

## Architecture Notes

- **Service Discovery**: Uses gRPC reflection over HTTP/2
- **Protocol Support**: REST, Connect, gRPC, gRPC-Web
- **Middleware Order**: CORS → Auth → Rate Limit → Circuit Breaker → Vanguard
- **Dynamic Configuration**: No code changes needed to add services

