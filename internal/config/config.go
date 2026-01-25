package config

import (
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Port                    string
	ServiceURLs             []string
	UserServiceURL          string
	PublicEndpoints         map[string]bool
	InternalEndpoints       map[string]bool // RPCs blocked from client access and reflection
	EnableReflection        bool
	RedisMode               string
	RedisAddr               string
	RedisSentinelAddrs      []string
	RedisMasterName         string
	RedisPassword           string
	RedisSentinelPassword   string
	RedisKeyPrefix          string
	JWTSecret               string
	RateLimitPerMin         int
	RateLimitPerHour        int
	CircuitBreakerThreshold int
	ServiceWaitTimeout      time.Duration
}

func Load() (*Config, error) {
	// Load .env file if it exists
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, relying on environment variables")
	}

	// Redis Configuration
	redisMode := getEnv("REDIS_MODE", "standalone")
	sentinelAddrs := strings.Split(getEnv("REDIS_SENTINEL_ADDRS", ""), ",")
	// Filter out empty strings from sentinel addresses
	filteredSentinelAddrs := make([]string, 0)
	for _, addr := range sentinelAddrs {
		if addr != "" {
			filteredSentinelAddrs = append(filteredSentinelAddrs, addr)
		}
	}

	cfg := &Config{
		Port:                    getEnv("PORT", "8080"),
		EnableReflection:        getEnvBool("ENABLE_REFLECTION", true),
		UserServiceURL:          getEnv("SERVICE_URL_USER", "http://user-service:8001"), // Default for k8s
		RedisMode:               redisMode,
		RedisAddr:               getEnv("REDIS_ADDR", "localhost:6379"),
		RedisSentinelAddrs:      filteredSentinelAddrs,
		RedisMasterName:         getEnv("REDIS_MASTER_NAME", "mymaster"),
		RedisPassword:           getEnv("REDIS_PASSWORD", ""),
		RedisSentinelPassword:   getEnv("REDIS_SENTINEL_PASSWORD", ""),
		RedisKeyPrefix:          getEnv("REDIS_KEY_PREFIX", "gateway"),
		JWTSecret:               getEnv("JWT_SECRET", "secret-key-change-in-production"),
		RateLimitPerMin:         getEnvInt("RATE_LIMIT_PER_MIN", 60),
		RateLimitPerHour:        getEnvInt("RATE_LIMIT_PER_HOUR", 1000),
		CircuitBreakerThreshold: getEnvInt("CIRCUIT_BREAKER_THRESHOLD", 5),
		ServiceWaitTimeout:      getEnvDuration("SERVICE_WAIT_TIMEOUT", 10*time.Minute),
	}

	// Auto-discover service URLs from environment variables with prefix SERVICE_URL_
	cfg.ServiceURLs = discoverServiceURLs()

	// Validate that at least one service URL is provided
	if len(cfg.ServiceURLs) == 0 {
		return nil, fmt.Errorf("no service URLs configured: at least one SERVICE_URL_* environment variable is required (e.g., SERVICE_URL_USER=localhost:8081)")
	}

	// Auto-discover public endpoints from environment variables with prefix PUBLIC_ENDPOINT_
	// Falls back to default list if none configured
	cfg.PublicEndpoints = discoverPublicEndpoints()

	// Auto-discover internal endpoints from environment variables with prefix INTERNAL_ENDPOINT_
	// Falls back to default list if none configured
	cfg.InternalEndpoints = discoverInternalEndpoints()

	return cfg, nil
}

// discoverServiceURLs discovers all service URLs from environment variables
// with the prefix "SERVICE_URL_". The suffix after the prefix can be anything
// (it's ignored - only the URL value matters).
//
// ConnectRPC services run over HTTP/HTTPS, so URLs should use http:// or https:// schemes.
// The http:// prefix is optional and will be added automatically if no scheme is present.
// For example:
//
//	export SERVICE_URL_USER=localhost:8081          # http:// will be added automatically
//	export SERVICE_URL_VIDEO=localhost:8082         # http:// will be added automatically
//	export SERVICE_URL_FEED=localhost:8084         # http:// will be added automatically
//	export SERVICE_URL_INTERACTION=localhost:8083    # http:// will be added automatically
//
// You can also use full URLs with explicit schemes:
//
//	export SERVICE_URL_USER=http://localhost:8081
//	export SERVICE_URL_VIDEO=https://api.example.com:8082
//
// The gateway will automatically discover and proxy all services from these URLs
// using gRPC reflection. Just add a new environment variable and restart the gateway.
//
// Returns a sorted slice of unique service URLs (duplicates are automatically removed).
func discoverServiceURLs() []string {
	prefix := "SERVICE_URL_"
	serviceURLs := make(map[string]bool)

	// Iterate through all environment variables
	for _, env := range os.Environ() {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := parts[0]
		value := strings.TrimSpace(parts[1])

		// Check if the key starts with our prefix
		if strings.HasPrefix(key, prefix) {
			if value != "" {
				// Normalize URL: add http:// if no scheme is present
				normalizedURL := normalizeServiceURL(value)
				serviceURLs[normalizedURL] = true
			}
		}
	}

	// Convert map to sorted slice for consistent ordering
	result := make([]string, 0, len(serviceURLs))
	for url := range serviceURLs {
		result = append(result, url)
	}
	sort.Strings(result)

	return result
}

// normalizeServiceURL adds http:// prefix if no scheme is present in the URL.
// If the URL already has a scheme (http://, https://, etc.), it's returned as-is.
func normalizeServiceURL(url string) string {
	url = strings.TrimSpace(url)
	if url == "" {
		return url
	}

	// Check if URL already has a scheme
	if strings.Contains(url, "://") {
		return url
	}

	// Add http:// prefix if no scheme is present
	return "http://" + url
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intVal, err := strconv.Atoi(value); err == nil {
			return intVal
		}
	}
	return defaultValue
}

func getEnvBool(key string, defaultValue bool) bool {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	}
	return strings.ToLower(value) == "true" || value == "1"
}

// getEnvDuration parses a duration from an environment variable.
// If the variable is empty or invalid, it returns the default value.
func getEnvDuration(key string, defaultValue time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		log.Printf("Warning: invalid duration for %s: %s, using default %s", key, value, defaultValue)
		return defaultValue
	}
	return duration
}

// defaultPublicEndpoints are the default endpoints that don't require authentication
// These are used if no PUBLIC_ENDPOINT_* environment variables are set
var defaultPublicEndpoints = []string{
	// Health check
	"/health",

	// gRPC/Connect Reflection (for service discovery tools)
	"/grpc.reflection.v1.ServerReflection/ServerReflectionInfo",
	"/grpc.reflection.v1alpha.ServerReflection/ServerReflectionInfo",

	// User registration & login
	"/user.v1.UserService/Register",
	"/user.v1.UserService/Authenticate",

	// Email Verification (Registration Flow)
	"/user.v1.UserService/ResendRegisterOTP",
	"/user.v1.UserService/VerifyRegisterOTP",

	// Token validation (internal use by gateway)
	"/user.v1.UserService/ValidateToken",

	// Phone OTP login
	"/user.v1.UserService/SendPhoneLoginOTP",
	"/user.v1.UserService/VerifyPhoneLoginOTP",

	// Google OAuth
	"/user.v1.UserService/GoogleAuth",
	"/user.v1.UserService/GetGoogleAuthURL",
	"/user.v1.UserService/GoogleAuthCallback",

	// Token management
	"/user.v1.UserService/RefreshToken",
}

// discoverPublicEndpoints discovers all public endpoints from environment variables
// with the prefix "PUBLIC_ENDPOINT_". If no environment variables are set, it falls
// back to the default list.
//
// For example:
//
//	export PUBLIC_ENDPOINT_1=/user.v1.UserService/CreateUser
//	export PUBLIC_ENDPOINT_2=/user.v1.UserService/Authenticate
//	export PUBLIC_ENDPOINT_HEALTH=/health
//
// The suffix after the prefix can be anything (it's ignored - only the endpoint value matters).
// Returns a map for O(1) lookups.
func discoverPublicEndpoints() map[string]bool {
	prefix := "PUBLIC_ENDPOINT_"
	endpoints := make(map[string]bool)

	// Iterate through all environment variables
	for _, env := range os.Environ() {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := parts[0]
		value := strings.TrimSpace(parts[1])

		// Check if the key starts with our prefix
		if strings.HasPrefix(key, prefix) {
			if value != "" {
				// Normalize: ensure leading slash
				if !strings.HasPrefix(value, "/") {
					value = "/" + value
				}
				endpoints[value] = true
			}
		}
	}

	// If no endpoints found in env, use defaults
	if len(endpoints) == 0 {
		for _, ep := range defaultPublicEndpoints {
			endpoints[ep] = true
		}
	}

	return endpoints
}

// IsPublicEndpoint checks if a path matches any public endpoint in the config
func (c *Config) IsPublicEndpoint(path string) bool {
	// Normalize path - remove trailing slash
	path = strings.TrimSuffix(path, "/")

	// Direct lookup (O(1))
	if c.PublicEndpoints[path] {
		return true
	}

	// Check with leading slash if not present
	if !strings.HasPrefix(path, "/") {
		if c.PublicEndpoints["/"+path] {
			return true
		}
	}

	// Check if path ends with any public endpoint (for proxied paths)
	for endpoint := range c.PublicEndpoints {
		endpointPath := strings.TrimPrefix(endpoint, "/")
		if strings.HasSuffix(path, "/"+endpointPath) || strings.HasSuffix(path, endpoint) {
			return true
		}
	}

	return false
}

// defaultInternalEndpoints are the default endpoints that are internal-only (service-to-service)
// These are used if no INTERNAL_ENDPOINT_* environment variables are set
var defaultInternalEndpoints = []string{
	// User Service - Service-to-Service Only
	"/user.v1.UserService/ValidateToken", // Gateway JWT validation
	"/user.v1.UserService/GetUser",       // Service-to-service user lookup

	// Interactions Service - Service-to-Service Only
	"/ixns.v1.InteractionsService/GetUserEngagementProfile",       // ML/personalization
	"/ixns.v1.InteractionsService/BatchGetVideoInteractionStates", // Performance optimization

	// NOTE: Admin-only RPCs (ListUsers, GetUsersByRole, DeleteUser, BanUser, etc.)
	// are NOT included here - they are accessible via gateway with admin role
	// and are configured in service AdminEndpoints config for role-based access
	//
	// NOTE: GetUserLikes and GetUserBookmarks are client-facing (accessible via gateway with auth)
}

// discoverInternalEndpoints discovers all internal endpoints from environment variables
// with the prefix "INTERNAL_ENDPOINT_". If no environment variables are set, it falls
// back to the default list.
//
// For example:
//
//	export INTERNAL_ENDPOINT_1=/user.v1.UserService/ValidateToken
//	export INTERNAL_ENDPOINT_2=/user.v1.UserService/GetUser
//	export INTERNAL_ENDPOINT_3=/ixns.v1.InteractionsService/GetUserEngagementProfile
//
// The suffix after the prefix can be anything (it's ignored - only the endpoint value matters).
// Returns a map for O(1) lookups.
func discoverInternalEndpoints() map[string]bool {
	prefix := "INTERNAL_ENDPOINT_"
	endpoints := make(map[string]bool)

	// Iterate through all environment variables
	for _, env := range os.Environ() {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := parts[0]
		value := strings.TrimSpace(parts[1])

		// Check if the key starts with our prefix
		if strings.HasPrefix(key, prefix) {
			if value != "" {
				// Normalize: ensure leading slash
				if !strings.HasPrefix(value, "/") {
					value = "/" + value
				}
				endpoints[value] = true
			}
		}
	}

	// If no endpoints found in env, use defaults
	if len(endpoints) == 0 {
		for _, ep := range defaultInternalEndpoints {
			endpoints[ep] = true
		}
	}

	return endpoints
}

// IsInternalEndpoint checks if a path matches any internal endpoint in the config
func (c *Config) IsInternalEndpoint(path string) bool {
	// Normalize path - remove trailing slash
	path = strings.TrimSuffix(path, "/")

	// Direct lookup (O(1))
	if c.InternalEndpoints[path] {
		return true
	}

	// Check with leading slash if not present
	if !strings.HasPrefix(path, "/") {
		if c.InternalEndpoints["/"+path] {
			return true
		}
	}

	// Check if path ends with any internal endpoint (for proxied paths)
	for endpoint := range c.InternalEndpoints {
		endpointPath := strings.TrimPrefix(endpoint, "/")
		if strings.HasSuffix(path, "/"+endpointPath) || strings.HasSuffix(path, endpoint) {
			return true
		}
	}

	return false
}
