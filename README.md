# API Gateway

The API Gateway is a dynamic, protocol-aware gateway built with ConnectRPC Vanguard. It automatically discovers services via gRPC reflection and provides authentication and rate limiting for all backend services.

## Features

- **Dynamic Service Discovery**: Automatically discovers services via gRPC reflection - no code changes needed when adding new services
- **Protocol Transcoding**: Supports REST, Connect, gRPC, and gRPC-Web protocols
- **Authentication & Authorization**: Validates JWT tokens via User Service, with configurable public endpoints
- **Rate Limiting**: Per-user and per-IP rate limiting using Redis
- **Request Routing**: Routes requests to appropriate microservices using Vanguard transcoder
- **Liveness & Readiness**: `/health` (liveness) and `/ready` (readiness; requires discovered services and at least one reachable backend)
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
        ├─ Dynamic Service Discovery (via Reflection)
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

#### Required
- **SERVICE_URL_***: Backend service URLs (at least one required)
  - Format: `SERVICE_URL_USER=localhost:8081` (http:// prefix optional)
  - Multiple services: `SERVICE_URL_VIDEO=localhost:8082`, `SERVICE_URL_FEED=localhost:8084`, etc.
  - The gateway automatically discovers all services from these URLs using reflection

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

1. **Backend services must have reflection enabled**:
   - Services need HTTP/2 (h2c) support for reflection
   - Add to service's `main.go`:
     ```go
     import (
         "golang.org/x/net/http2"
         "golang.org/x/net/http2/h2c"
     )
     
     // Wrap handler with h2c
     h = h2c.NewHandler(h, &http2.Server{})
     ```

2. **Redis** (for rate limiting):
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
2. Discover all services from `SERVICE_URL_*` environment variables
3. Initialize Vanguard transcoder with discovered services
4. Start listening on the configured port

## Public Endpoints

The following endpoints don't require authentication (configured in `internal/config/config.go`):

- `/user.v1.UserService/Authenticate`
- `/user.v1.UserService/CreateUser`
- `/user.v1.UserService/SendOTP`
- `/user.v1.UserService/VerifyOTP`
- `/health` — liveness
- `/ready` — readiness (200 only when services are discovered and at least one backend is reachable)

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

## Adding New Services

To add a new service (e.g., video-service):

1. **Ensure the service has reflection enabled** (see Prerequisites above)

2. **Add environment variable**:
   ```bash
   # In .env file
   SERVICE_URL_VIDEO=localhost:8082
   ```

3. **Restart the gateway** - it will automatically discover and proxy the new service!

No code changes needed. The gateway uses dynamic reflection to discover all services.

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
   
   # Readiness (200 when gateway has discovered services and a backend is reachable)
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

### "no service URLs configured" error
- Ensure at least one `SERVICE_URL_*` environment variable is set
- Check that `.env` file exists and is loaded correctly

### "HTTP Version Not Supported" error
- Backend service needs HTTP/2 (h2c) support for reflection
- See Prerequisites section above

### "no services discovered" error
- Verify backend service has reflection enabled (`ENABLE_REFLECTION=true`)
- Check backend service is running and accessible
- Ensure backend service has h2c handler configured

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
