# API Gateway

The API Gateway is a protocol-aware gateway built with ConnectRPC Vanguard. It uses a static, compile-time service registry from `vihi-gen-go` and provides authentication and rate limiting for all backend services.

## Features

- **Generated Static Registry**: Builds compile-time service definitions from `vihi-gen-go` connect packages
- **Protocol Transcoding**: Supports REST, Connect, gRPC, and gRPC-Web protocols
- **Authentication & Authorization**: Validates JWT tokens via User Service, with configurable public endpoints
- **Rate Limiting**: Per-user and per-IP rate limiting using Redis
- **Request Routing**: Routes requests to appropriate microservices using Vanguard transcoder
- **Liveness & Readiness**: `/health` (liveness) and `/ready` (readiness; requires at least one configured/routed service and one reachable backend)
- **CORS Support**: Handles cross-origin requests
- **Internal services**: Services whose name starts with `Internal` (e.g. `InternalVideoService`) are not discovered for routing and are excluded from gateway reflection (symbol lookups return NotFound)

## Architecture

```
Client (REST/Connect/gRPC/gRPC-Web)
    ↓
Gateway (Port 8080)
    ├─ CORS Middleware
    ├─ Authentication Middleware (checks public endpoints)
    ├─ Rate Limiting Middleware
    └─ Vanguard Transcoder
        ├─ Static Service Registry (vihi-gen-go)
        └─ Protocol Transcoding
    ↓
Backend Services (User Service, Video Service, etc.)
```

## Configuration

The gateway automatically loads configuration from a `.env` file in the gateway directory. Create one from `env.example`:

```bash
cp env.example .env
# Edit .env with your configuration
```

### Environment Variables

#### Service Routing
- **SERVICE_URL_***: Backend service URLs for static registry entries
  - Format: `SERVICE_URL_USER=localhost:8081` (http:// prefix optional)
  - Known keys include: `USER`, `VIDEO`, `INTERACTION`, `CHAT`, `SEARCH`, `FEED`, `FEED_ML`, `NOTIFICATION`, `BOOKING`, `AI`
  - Only configured keys are routed and exposed via gateway reflection
  - If no service URLs are configured, gateway starts but `/ready` remains not ready

#### Optional
- `PORT`: Gateway port (default: 8080)
- `REDIS_ADDR`: Redis server address (default: localhost:6379)
- `REDIS_PASSWORD`: Redis password (optional)
- `JWT_SECRET`: JWT secret key for token validation (must match user-service)
- `RATE_LIMIT_PER_MIN`: Requests per minute per user/IP (default: 60)
- `RATE_LIMIT_PER_HOUR`: Requests per hour per user/IP (default: 1000)

### Example .env File

```bash
PORT=8080

# Service URLs - add as many as needed
SERVICE_URL_USER=localhost:8081
SERVICE_URL_VIDEO=localhost:8082
SERVICE_URL_FEED=localhost:8084

# Redis
REDIS_ADDR=localhost:6379
REDIS_PASSWORD=

# JWT
JWT_SECRET=your-secret-key-change-in-production

# Rate Limiting
RATE_LIMIT_PER_MIN=60
RATE_LIMIT_PER_HOUR=1000
```

## Running

### Prerequisites

1. **Redis** (for rate limiting):
   ```bash
   docker-compose up -d redis
   ```

### Start Gateway

```bash
cd vihi-gateway
go run cmd/server/main.go
```

The gateway will:
1. Load configuration from `.env` file
2. Build active service routing from `vihi-gen-go` service catalog + configured `SERVICE_URL_*`
3. Initialize Vanguard transcoder with registered services
4. Start listening on the configured port

## Public Endpoints

The following endpoints don't require authentication (configured in `internal/config/config.go`):

- `/user.v1.UserService/Authenticate`
- `/user.v1.UserService/CreateUser`
- `/user.v1.UserService/SendOTP`
- `/user.v1.UserService/VerifyOTP`
- `/health` — liveness
- `/ready` — readiness (200 only when at least one service is routed and one backend is reachable)

All other endpoints require a valid JWT token in the `Authorization: Bearer <token>` header.

### Adding Public Endpoints

Edit `vihi-gateway/internal/config/config.go`:

```go
var PublicEndpoints = []string{
    "/user.v1.UserService/Authenticate",
    "/user.v1.UserService/CreateUser",
    // Add more public endpoints here
    "/video.v1.VideoService/GetPublicVideos",
}
```

## Zero-Code Onboarding for New Services

When a new public service is added to proto definitions, gateway onboarding requires no manual registry code changes.

1. Update proto and publish/update `vihi-gen-go`.
2. Run `make update-sdk` (or `make generate-registry`) in `vihi-gateway`.
3. Set corresponding `SERVICE_URL_<KEY>` in gateway environment/deployment.
4. Restart gateway.

`make update-sdk` refreshes `vihi-gen-go` and regenerates `internal/gateway/static_registry_gen.go` automatically.

## API Usage

### Connect Protocol (Recommended)

```bash
curl -X POST http://localhost:8080/user.v1.UserService/Authenticate \
  -H "Content-Type: application/json" \
  -H "Connect-Protocol-Version: 1" \
  -d '{"email":"user@example.com","password":"password123"}'
```

### REST Protocol

Vanguard automatically provides REST endpoints based on HTTP transcoding annotations in your proto files.

### With Authentication

```bash
curl -X POST http://localhost:8080/user.v1.UserService/GetUser \
  -H "Content-Type: application/json" \
  -H "Connect-Protocol-Version: 1" \
  -H "Authorization: Bearer <your-jwt-token>" \
  -d '{"id":"user-id"}'
```

## Testing

### Manual Testing

1. **Start infrastructure**:
   ```bash
   docker-compose -f ../../configs/docker-compose.yml up -d
   ```

2. **Start User Service** (with reflection enabled):
   ```bash
   cd ../user-service
   go run cmd/server/main.go
   ```

3. **Start Gateway**:
   ```bash
   cd ../gateway
   go run cmd/server/main.go
   ```

4. **Test endpoints**:
   ```bash
   # Liveness
   curl http://localhost:8080/health
   
   # Readiness (200 when gateway has routed services and a backend is reachable)
   curl http://localhost:8080/ready
   
   # Authenticate (public)
   curl -X POST http://localhost:8080/user.v1.UserService/Authenticate \
     -H "Content-Type: application/json" \
     -H "Connect-Protocol-Version: 1" \
     -d '{"email":"test@test.com","password":"test123"}'
   
   # GetUser (protected - requires token)
   curl -X POST http://localhost:8080/user.v1.UserService/GetUser \
     -H "Content-Type: application/json" \
     -H "Connect-Protocol-Version: 1" \
     -H "Authorization: Bearer <token>" \
     -d '{"id":"user-id"}'
   ```

## Middleware Chain

Requests flow through the following middleware in order:

1. **CORS**: Handles cross-origin requests
2. **Authentication**: Validates JWT tokens (skipped for public endpoints)
3. **Rate Limiting**: Enforces per-user/IP limits using Redis
4. **Circuit Breaker**: Protects downstream services from failures
5. **Vanguard Transcoder**: Routes and transcodes requests to backend services

## Rate Limit Headers

The gateway includes rate limit information in response headers:

- `X-RateLimit-Limit-Minute`: Requests allowed per minute
- `X-RateLimit-Remaining-Minute`: Remaining requests this minute
- `X-RateLimit-Limit-Hour`: Requests allowed per hour
- `X-RateLimit-Remaining-Hour`: Remaining requests this hour

## Troubleshooting

### "service not found" for expected RPC
- Ensure the corresponding `SERVICE_URL_*` is configured (for example `SERVICE_URL_FEED_ML` for `feed.v1.FeedMLService`)
- Run `make update-sdk` if a new service was recently added to `vihi-gen-go`
- Restart gateway after env changes so active routing and reflection map is rebuilt

### Authentication not working
- Verify `JWT_SECRET` matches the secret used by user-service
- Check that public endpoints are correctly configured
- Ensure token is in format: `Authorization: Bearer <token>`

## Development

### Project Structure

```
vihi-gateway/
├── cmd/server/
│   └── main.go              # Gateway server entry point
├── internal/
│   ├── config/
│   │   └── config.go        # Configuration loading
│   ├── gateway/
│   │   └── vanguard.go      # Vanguard transcoder & service discovery
│   ├── health/
│   │   └── check.go         # Liveness/readiness and backend reachability
│   ├── middleware/
│   │   ├── auth.go          # Authentication middleware
│   │   └── ratelimit.go     # Rate limiting middleware
│   └── client/
│       └── user_service.go  # User service client for token validation
├── env.example              # Example environment configuration
└── README.md                # This file
```

### Building

```bash
go build -o gateway ./cmd/server
```

### Dependencies

Key dependencies:
- `connectrpc.com/vanguard`: Protocol transcoding
- `connectrpc.com/grpcreflect`: Service discovery via reflection
- `connectrpc.com/connect`: Connect RPC protocol
- `github.com/joho/godotenv`: Environment variable loading
