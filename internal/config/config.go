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
	Port                  string
	ServiceURLs           []string
	ServiceURLByKey       map[string]string
	UserServiceURL        string
	PublicEndpoints       map[string]bool
	EnableReflection      bool
	RedisMode             string
	RedisAddr             string
	RedisSentinelAddrs    []string
	RedisMasterName       string
	RedisPassword         string
	RedisSentinelPassword string
	RedisKeyPrefix        string
	RateLimitPerMin       int
	RateLimitPerHour      int
	EnableDebugLogging    bool
	EnableRequestTiming   bool
	// CORS Configuration
	CORSAllowedOrigins   []string
	CORSAllowCredentials bool
	// Trusted proxy configuration for client IP extraction
	TrustProxy bool
	GeoIP      GeoIPConfig
	// Service-to-service JWT auth for machine callbacks (e.g., Lambda -> gateway).
	ServiceJWTSecret     string
	ServiceJWTIssuer     string
	ServiceJWTAudience   string
	MachineEndpoints     map[string]bool
	RateLimitExemptPaths map[string]bool
}

type GeoIPConfig struct {
	Enabled          bool
	StrictStartup    bool
	DBPath           string
	CacheEnabled     bool
	CacheMaxEntries  int
	CacheTTL         time.Duration
	NegativeCacheTTL time.Duration
}

func Load() (*Config, error) {
	// Load .env file if it exists
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, relying on environment variables")
	}

	// Note: JWT validation is handled by user-service via RPC call.
	// Gateway does not need JWT_SECRET - it delegates all token validation.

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

	// CORS Configuration
	corsOrigins := getEnvSlice("CORS_ALLOWED_ORIGINS", []string{})
	if len(corsOrigins) == 0 {
		log.Println("Warning: CORS_ALLOWED_ORIGINS not set, defaulting to localhost only")
		corsOrigins = []string{"http://localhost:3000", "http://localhost:8080"}
	}

	serviceURLByKey := discoverServiceURLMap()
	if strings.TrimSpace(serviceURLByKey["NOTIFICATION"]) == "" {
		return nil, fmt.Errorf("SERVICE_URL_NOTIFICATION is required")
	}
	userServiceURL := serviceURLByKey["USER"]
	if userServiceURL == "" {
		userServiceURL = getEnv("SERVICE_URL_USER", "http://user-service:8001")
	}

	cfg := &Config{
		Port:                  getEnv("PORT", "8080"),
		EnableReflection:      getEnvBool("ENABLE_REFLECTION", true),
		UserServiceURL:        userServiceURL,
		RedisMode:             redisMode,
		RedisAddr:             getEnv("REDIS_ADDR", "localhost:6379"),
		RedisSentinelAddrs:    filteredSentinelAddrs,
		RedisMasterName:       getEnv("REDIS_MASTER_NAME", "mymaster"),
		RedisPassword:         getEnv("REDIS_PASSWORD", ""),
		RedisSentinelPassword: getEnv("REDIS_SENTINEL_PASSWORD", ""),
		RedisKeyPrefix:        getEnv("REDIS_KEY_PREFIX", "gateway"),
		RateLimitPerMin:       getEnvInt("RATE_LIMIT_PER_MIN", 60),
		RateLimitPerHour:      getEnvInt("RATE_LIMIT_PER_HOUR", 1000),
		EnableDebugLogging:    getEnvBool("ENABLE_DEBUG_LOGGING", false),
		EnableRequestTiming:   getEnvBool("ENABLE_REQUEST_TIMING", true),
		ServiceURLByKey:       serviceURLByKey,
		// CORS
		CORSAllowedOrigins:   corsOrigins,
		CORSAllowCredentials: getEnvBool("CORS_ALLOW_CREDENTIALS", true),
		// Trust proxy (set to true when behind load balancer/reverse proxy)
		TrustProxy: getEnvBool("TRUST_PROXY", true),
		GeoIP: GeoIPConfig{
			Enabled:          getEnvBool("GEOIP_ENABLED", true),
			StrictStartup:    getEnvBool("GEOIP_STRICT_STARTUP", true),
			DBPath:           getEnv("GEOIP_DB_PATH", "/var/lib/geoip/dbip-city-lite.mmdb"),
			CacheEnabled:     getEnvBool("GEOIP_CACHE_ENABLED", true),
			CacheMaxEntries:  getEnvInt("GEOIP_CACHE_MAX_ENTRIES", 50000),
			CacheTTL:         getEnvDuration("GEOIP_CACHE_TTL", 24*time.Hour),
			NegativeCacheTTL: getEnvDuration("GEOIP_NEGATIVE_CACHE_TTL", 5*time.Minute),
		},
		// Service JWT auth for machine callbacks
		ServiceJWTSecret:   getEnv("SERVICE_JWT_SECRET", ""),
		ServiceJWTIssuer:   getEnv("SERVICE_JWT_ISSUER", "vihi-video-orchestrator"),
		ServiceJWTAudience: getEnv("SERVICE_JWT_AUDIENCE", "vihi-gateway"),
	}

	cfg.RateLimitExemptPaths = discoverRateLimitExemptPaths()

	// Build service URL list from keyed SERVICE_URL_* map.
	cfg.ServiceURLs = serviceURLValuesSorted(cfg.ServiceURLByKey)

	if len(cfg.ServiceURLs) == 0 {
		log.Println("Warning: no SERVICE_URL_* configured; gateway will start with no routed services and reflection will expose none")
	}

	// Auto-discover public endpoints from environment variables with prefix PUBLIC_ENDPOINT_.
	// Falls back to default list if none configured.
	cfg.PublicEndpoints = discoverPublicEndpoints()
	// Auto-discover machine-auth endpoints from environment variables with prefix MACHINE_ENDPOINT_.
	// Falls back to defaults if none configured.
	cfg.MachineEndpoints = discoverMachineEndpoints()

	return cfg, nil
}

// discoverServiceURLMap discovers service URLs from environment variables with
// prefix SERVICE_URL_ and returns a keyed map where key is the suffix (e.g. USER).
func discoverServiceURLMap() map[string]string {
	prefix := "SERVICE_URL_"
	serviceURLByKey := make(map[string]string)

	// Iterate through all environment variables
	for _, env := range os.Environ() {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := parts[0]
		value := strings.TrimSpace(parts[1])

		if !strings.HasPrefix(key, prefix) {
			continue
		}
		suffix := strings.TrimPrefix(key, prefix)
		if suffix == "" || value == "" {
			continue
		}
		serviceURLByKey[suffix] = normalizeServiceURL(value)
	}

	return serviceURLByKey
}

func serviceURLValuesSorted(serviceURLByKey map[string]string) []string {
	if len(serviceURLByKey) == 0 {
		return nil
	}
	keys := make([]string, 0, len(serviceURLByKey))
	for key := range serviceURLByKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	result := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		url := serviceURLByKey[key]
		if url == "" || seen[url] {
			continue
		}
		seen[url] = true
		result = append(result, url)
	}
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

// getEnvSlice parses a comma-separated environment variable into a slice
func getEnvSlice(key string, defaultValue []string) []string {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// discoverRateLimitExemptPaths builds the set of paths that bypass the per-IP
// rate limiter: configured long-lived streaming endpoints, plus the
// liveness/readiness probes which must NEVER be rate-limited. The kubelet polls
// /health and /ready from the node IP; under request/probe load that single IP
// can exceed the per-IP limit, the probe gets a 429, and the liveness failure
// crash-loops the gateway (and blocks rollouts). The probes are force-added even
// if RATE_LIMIT_EXEMPT_PATHS is overridden.
func discoverRateLimitExemptPaths() map[string]bool {
	exemptSlice := getEnvSlice("RATE_LIMIT_EXEMPT_PATHS", []string{
		"/notification.v1.NotificationService/NotificationStream",
		"/chat.v1.ChatService/MessageStream",
		"/user.v1.UserService/PresenceStream",
	})
	exemptMap := make(map[string]bool)
	for _, p := range exemptSlice {
		exemptMap[p] = true
	}
	exemptMap["/health"] = true
	exemptMap["/ready"] = true
	return exemptMap
}

// defaultPublicEndpoints are the default endpoints that don't require authentication
// These are used if no PUBLIC_ENDPOINT_* environment variables are set
var defaultPublicEndpoints = []string{
	// Health check (liveness) and readiness
	"/health",
	"/ready",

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

	// Interaction read (comments, engagement stats – no auth required for viewing)
	"/interaction.v1.InteractionService/GetContentComments",
	"/interaction.v1.InteractionService/GetCommentReplies",
	"/interaction.v1.InteractionService/GetContentShares",
	"/interaction.v1.InteractionService/GetContentEngagementStats",

	// Guest browse: catalog discovery + serviceability are unauthenticated so a
	// user can browse the marketplace before signing in. Each handler tolerates
	// an empty identity (the gateway strips identity headers on public paths).
	// DELIBERATELY EXCLUDED — keep these authenticated/internal:
	//   - /booking.v1.BookingService/GetProAvailability (slot grid = scraping surface)
	//   - all /booking.v1.BookingService/{Get,Add,Remove,UpdateCartItemSlot,Clear}Cart*
	//   - CreateBooking / UpsertAddress / InternalUserService/* (commit + identity-bound)
	"/booking.v1.BookingService/ListServiceCategories",
	"/booking.v1.BookingService/ListServicesInCategory",
	"/booking.v1.BookingService/ListCatalogItems",
	"/booking.v1.BookingService/ListProsForService",
	"/booking.v1.BookingService/GetProStorefront",
	"/booking.v1.BookingService/ListHomeBanners",
	"/booking.v1.BookingService/ListTopPros",
	"/user.v1.UserService/CheckServiceability",
	"/user.v1.UserService/ListServedAreas",
	// Guest Takes preview: public shoppable-Takes feed + the anonymous CDN media
	// token that lets a guest play that HLS. GetWatchProsFeed's handler tolerates
	// a nil user; the media token carries no identity.
	"/feed.v1.FeedService/GetWatchProsFeed",
	"/user.v1.UserService/IssueGuestMediaToken",
	// Guest funnel analytics: anonymous, device-keyed telemetry. Identity is
	// stripped here (the event never carries a user); the device->account stitch
	// uses the AUTHED LinkGuestDevice, which deliberately stays non-public.
	"/interaction.v1.InteractionService/TrackFunnelEvent",
}

// defaultMachineEndpoints are paths that can be reached with service JWTs.
var defaultMachineEndpoints = []string{
	"/video.v1.InternalVideoService/BatchAddVideoFiles",
	"/video.v1.InternalVideoService/UpdateVideoStatus",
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

// discoverMachineEndpoints discovers all machine-auth endpoints from environment variables
// with the prefix "MACHINE_ENDPOINT_". If none are set, default machine endpoints are used.
func discoverMachineEndpoints() map[string]bool {
	prefix := "MACHINE_ENDPOINT_"
	endpoints := make(map[string]bool)

	for _, env := range os.Environ() {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := parts[0]
		value := strings.TrimSpace(parts[1])
		if !strings.HasPrefix(key, prefix) || value == "" {
			continue
		}

		if !strings.HasPrefix(value, "/") {
			value = "/" + value
		}
		endpoints[value] = true
	}

	if len(endpoints) == 0 {
		for _, ep := range defaultMachineEndpoints {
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

// IsMachineEndpoint checks if a path is enabled for service JWT authentication.
func (c *Config) IsMachineEndpoint(path string) bool {
	path = strings.TrimSuffix(path, "/")

	if c.MachineEndpoints[path] {
		return true
	}
	if !strings.HasPrefix(path, "/") && c.MachineEndpoints["/"+path] {
		return true
	}

	for endpoint := range c.MachineEndpoints {
		endpointPath := strings.TrimPrefix(endpoint, "/")
		if strings.HasSuffix(path, "/"+endpointPath) || strings.HasSuffix(path, endpoint) {
			return true
		}
	}

	return false
}

// IsRateLimitExempt checks if a path is exempt from rate limiting.
func (c *Config) IsRateLimitExempt(path string) bool {
	path = strings.TrimSuffix(path, "/")

	if c.RateLimitExemptPaths[path] {
		return true
	}
	if !strings.HasPrefix(path, "/") && c.RateLimitExemptPaths["/"+path] {
		return true
	}

	for endpoint := range c.RateLimitExemptPaths {
		endpointPath := strings.TrimPrefix(endpoint, "/")
		if strings.HasSuffix(path, "/"+endpointPath) || strings.HasSuffix(path, endpoint) {
			return true
		}
	}

	return false
}
