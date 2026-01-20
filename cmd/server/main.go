package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/rs/cors"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"vihi-gateway/internal/client"
	"vihi-gateway/internal/config"
	"vihi-gateway/internal/gateway"
	"vihi-gateway/internal/health"
	"vihi-gateway/internal/middleware"
)

func main() {
	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}

	// Initialize Redis client for rate limiting
	var redisClient *redis.Client
	ctx := context.Background()

	if cfg.RedisMode == "sentinel" {
		// Sentinel mode
		if len(cfg.RedisSentinelAddrs) == 0 {
			log.Fatalf("REDIS_SENTINEL_ADDRS is required when REDIS_MODE=sentinel")
		}
		failoverOpts := &redis.FailoverOptions{
			MasterName:    cfg.RedisMasterName,
			SentinelAddrs: cfg.RedisSentinelAddrs,
			Password:      cfg.RedisPassword,
			DB:            0,
		}
		// Set Sentinel password if provided (for authenticated Sentinel nodes)
		if cfg.RedisSentinelPassword != "" {
			failoverOpts.SentinelPassword = cfg.RedisSentinelPassword
		}
		redisClient = redis.NewFailoverClient(failoverOpts)
		log.Printf("Initialized Redis client in sentinel mode (master: %s, sentinels: %v)", cfg.RedisMasterName, cfg.RedisSentinelAddrs)
	} else {
		// Standalone mode
		redisClient = redis.NewClient(&redis.Options{
			Addr:     cfg.RedisAddr,
			Password: cfg.RedisPassword,
			DB:       0,
		})
		log.Printf("Initialized Redis client in standalone mode (addr: %s)", cfg.RedisAddr)
	}
	defer redisClient.Close()

	// Test Redis connection
	if err := redisClient.Ping(ctx).Err(); err != nil {
		log.Printf("Warning: Failed to connect to Redis: %v. Rate limiting will not work.", err)
	} else {
		log.Println("Successfully connected to Redis")
	}

	// Initialize User Service client for authentication (use first service URL)
	// Note: This assumes the first service URL is the user service for token validation
	// In a production setup, you might want to configure this explicitly
	authServiceURL := cfg.ServiceURLs[0]
	userServiceClient := client.NewUserServiceClient(authServiceURL)

	// Wait for dependent services to be ready
	// This prevents the gateway from starting before its backends are available,
	// which is critical for the "wait on boot" requirement.
	if err := health.WaitForServices(cfg.ServiceURLs, cfg.ServiceWaitTimeout); err != nil {
		log.Fatalf("Failed to wait for services: %v", err)
	}

	// Initialize Vanguard gateway with dynamic service discovery from all configured services
	log.Printf("Initializing Vanguard gateway with service discovery from %d backend(s)...", len(cfg.ServiceURLs))
	if len(cfg.ServiceURLs) > 0 {
		log.Printf("Service URLs: %v", cfg.ServiceURLs)
	}
	vanguardGateway, err := gateway.NewGateway(cfg.ServiceURLs)
	if err != nil {
		log.Fatalf("Failed to initialize Vanguard gateway: %v", err)
	}
	log.Println("Vanguard gateway initialized successfully")

	// Initialize middlewares
	authMiddleware := middleware.NewAuthMiddleware(userServiceClient, cfg.JWTSecret, cfg)
	rateLimitMiddleware := middleware.NewRateLimitMiddleware(redisClient, cfg.RedisKeyPrefix, cfg.RateLimitPerMin, cfg.RateLimitPerHour)
	circuitBreakerMiddleware := middleware.NewCircuitBreakerMiddleware(cfg.CircuitBreakerThreshold, 30*time.Second)

	// Setup HTTP mux
	mux := http.NewServeMux()

	// Health check endpoint
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	// Register reflection handlers if enabled (aggregates all backend services)
	if cfg.EnableReflection {
		reflectPath, reflectHandler := vanguardGateway.ReflectionHandler()
		reflectPathV1Alpha, reflectHandlerV1Alpha := vanguardGateway.ReflectionHandlerV1Alpha()
		mux.Handle(reflectPath, reflectHandler)
		mux.Handle(reflectPathV1Alpha, reflectHandlerV1Alpha)
		log.Printf("Reflection enabled: exposing %d service(s) at %s", len(vanguardGateway.ServiceNames()), reflectPath)
	}

	// Setup Vanguard handler for all other routes
	mux.Handle("/", vanguardGateway.Handler())

	// Apply middlewares (auth -> rate limit -> circuit breaker -> vanguard)
	handler := authMiddleware.Authenticate(
		rateLimitMiddleware.RateLimit(
			circuitBreakerMiddleware.CircuitBreak("user-service")(
				mux,
			),
		),
	)

	// CORS middleware
	c := cors.New(cors.Options{
		AllowedOrigins: []string{"*"},
		AllowedMethods: []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders: []string{"*"},
	})

	handler = c.Handler(handler)

	// Wrap with h2c for HTTP/2 Cleartext support (required for gRPC/Connect reflection)
	h2cHandler := h2c.NewHandler(handler, &http2.Server{})

	// Start server
	server := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: h2cHandler,
	}

	go func() {
		log.Printf("Gateway starting on port %s", cfg.Port)
		log.Printf("Configured %d service URL(s): %v", len(cfg.ServiceURLs), cfg.ServiceURLs)
		log.Printf("Configured %d public endpoint(s)", len(cfg.PublicEndpoints))
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed: %v", err)
		}
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down gateway...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("Gateway exited")
}
