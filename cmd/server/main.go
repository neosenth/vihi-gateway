package main

import (
	"context"
	"fmt"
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
	"vihi-gateway/internal/geoip"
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

	// Initialize User Service client for authentication
	// We use the explicitly configured UserServiceURL to avoid issues with service discovery sorting
	userServiceClient := client.NewUserServiceClient(cfg.UserServiceURL)

	// Start immediately and let /ready report backend reachability. This keeps
	// gateway boot decoupled from backend rollout order and avoids crash loops
	// while GitOps is still converging the rest of the stack.
	if len(cfg.ServiceURLs) == 0 {
		log.Println("No SERVICE_URL_* configured; /ready will stay not ready until backends are configured")
	}

	geoIPResolver, err := openGeoIPResolver(cfg.GeoIP)
	if err != nil {
		log.Fatal(err)
	}
	if geoIPResolver != nil {
		defer geoIPResolver.Close()
	}

	// Initialize Vanguard gateway with static service registry mapped to configured backends.
	log.Printf("Initializing Vanguard gateway with static service registry against %d backend(s)...", len(cfg.ServiceURLs))
	if len(cfg.ServiceURLs) > 0 {
		log.Printf("Service URLs: %v", cfg.ServiceURLs)
	}
	vanguardGateway, err := gateway.NewGateway(cfg.ServiceURLByKey, cfg.EnableDebugLogging, cfg.MachineEndpoints)
	if err != nil {
		log.Fatalf("Failed to initialize Vanguard gateway: %v", err)
	}
	log.Println("Vanguard gateway initialized successfully")

	// Initialize middlewares
	// Note: Auth middleware validates tokens by calling user-service, not locally
	authMiddleware := middleware.NewAuthMiddleware(userServiceClient, cfg)
	rateLimitMiddleware := middleware.NewRateLimitMiddleware(redisClient, cfg.RedisKeyPrefix, cfg.RateLimitPerMin, cfg.RateLimitPerHour, cfg.TrustProxy, cfg.RateLimitExemptPaths)
	geoIPMiddleware := middleware.NewGeoIPMiddleware(geoIPResolver, cfg.GeoIP.Enabled)
	timingMiddleware := middleware.NewTimingMiddleware(cfg.EnableRequestTiming)

	// Setup HTTP mux
	mux := http.NewServeMux()

	// Health check endpoint (liveness)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	// Readiness: 200 only if gateway has discovered services and at least one backend is reachable
	mux.HandleFunc("/ready", health.ReadyHandler(vanguardGateway.ServiceNames, cfg.ServiceURLs, 2*time.Second))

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

	// Apply middlewares (timing -> auth -> rate limit -> geoip -> vanguard)
	// Timing middleware is outermost to capture full request duration including auth/rate limiting
	handler := timingMiddleware.Timing(
		authMiddleware.Authenticate(
			rateLimitMiddleware.RateLimit(
				geoIPMiddleware.Enrich(mux),
			),
		),
	)

	// CORS middleware - Use configured origins instead of wildcard
	c := cors.New(cors.Options{
		AllowedOrigins:   cfg.CORSAllowedOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token", "Connect-Protocol-Version", "X-Requested-With"},
		ExposedHeaders:   []string{"X-RateLimit-Limit-Minute", "X-RateLimit-Remaining-Minute", "X-RateLimit-Limit-Hour", "X-RateLimit-Remaining-Hour"},
		AllowCredentials: cfg.CORSAllowCredentials,
		MaxAge:           300,
	})
	log.Printf("CORS configured with origins: %v", cfg.CORSAllowedOrigins)

	handler = c.Handler(handler)

	// Wrap with h2c for HTTP/2 Cleartext support (required for gRPC/Connect reflection)
	h2cHandler := h2c.NewHandler(handler, &http2.Server{})

	// Start server with timeouts that allow long-lived bidi streams (e.g. MessageStream).
	// ReadHeaderTimeout: limit time to read headers (slowloris protection).
	// ReadTimeout/WriteTimeout: 0 so request/response body copy can run indefinitely for streaming.
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           h2cHandler,
		ReadHeaderTimeout: 30 * time.Second,
		ReadTimeout:       0, // Required for bidi: client keeps request body open; proxy must not timeout on body read
		WriteTimeout:      0, // Required for bidi: response stream stays open
		IdleTimeout:       30 * time.Minute,
	}

	go func() {
		log.Printf("Gateway starting on port %s", cfg.Port)
		log.Printf("Configured %d service URL(s): %v", len(cfg.ServiceURLs), cfg.ServiceURLs)
		log.Printf("Configured %d public endpoint(s)", len(cfg.PublicEndpoints))
		log.Printf("Request timing logging: %v", cfg.EnableRequestTiming)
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

func openGeoIPResolver(cfg config.GeoIPConfig) (*geoip.Resolver, error) {
	if !cfg.Enabled {
		log.Println("GeoIP header enrichment disabled")
		return nil, nil
	}
	resolver, err := geoip.NewResolver(cfg.DBPath, geoip.CacheConfig{
		Enabled:     cfg.CacheEnabled,
		MaxEntries:  cfg.CacheMaxEntries,
		TTL:         cfg.CacheTTL,
		NegativeTTL: cfg.NegativeCacheTTL,
	})
	if err != nil {
		if cfg.StrictStartup {
			return nil, fmt.Errorf("GeoIP database unavailable and GEOIP_STRICT_STARTUP=true: %w", err)
		}
		log.Printf("WARNING: GeoIP database unavailable, continuing without geo headers: %v", err)
		return nil, nil
	}
	log.Printf("GeoIP header enrichment enabled using %s", cfg.DBPath)
	return resolver, nil
}
