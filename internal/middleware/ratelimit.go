package middleware

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// HeaderClientIP is the standardized header for client IP forwarding
const HeaderClientIP = "X-Client-IP"

type RateLimitMiddleware struct {
	redisClient *redis.Client
	keyPrefix   string
	perMin      int
	perHour     int
	trustProxy  bool
	exemptPaths map[string]bool
}

func NewRateLimitMiddleware(redisClient *redis.Client, keyPrefix string, perMin, perHour int, trustProxy bool, exemptPaths map[string]bool) *RateLimitMiddleware {
	return &RateLimitMiddleware{
		redisClient: redisClient,
		keyPrefix:   keyPrefix,
		perMin:      perMin,
		perHour:     perHour,
		trustProxy:  trustProxy,
		exemptPaths: exemptPaths,
	}
}

func (m *RateLimitMiddleware) RateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Extract and set real client IP for downstream services before any
		// rate-limit exemption, so exempt streams cannot forward spoofed headers.
		clientIP := m.extractClientIP(r)
		r.Header.Set(HeaderClientIP, clientIP)

		// Bypass rate limiting for configured long-lived streaming endpoints
		if m.exemptPaths != nil {
			path := strings.TrimSuffix(r.URL.Path, "/")
			if m.exemptPaths[path] || m.exemptPaths["/"+path] {
				next.ServeHTTP(w, r)
				return
			}
		}

		ctx := r.Context()

		// Get identifier (user ID or IP)
		identifier := m.getIdentifier(r, clientIP)

		// Check per-minute limit
		minKey := fmt.Sprintf("ratelimit:%s:min:%s", m.keyPrefix, identifier)
		minCount, err := m.redisClient.Incr(ctx, minKey).Result()
		if err != nil {
			// SECURITY: Log the error but continue (fail-open for general rate limiting)
			// The gateway rate limiting is a first line of defense; services have their own
			log.Printf("Rate limit Redis error (minute): %v - allowing request", err)
			minCount = 0
		} else {
			if minCount == 1 {
				m.redisClient.Expire(ctx, minKey, time.Minute)
			}
			if minCount > int64(m.perMin) {
				http.Error(w, "rate limit exceeded (per minute)", http.StatusTooManyRequests)
				return
			}
		}

		// Check per-hour limit
		hourKey := fmt.Sprintf("ratelimit:%s:hour:%s", m.keyPrefix, identifier)
		hourCount, err := m.redisClient.Incr(ctx, hourKey).Result()
		if err != nil {
			log.Printf("Rate limit Redis error (hour): %v - allowing request", err)
			hourCount = 0
		} else {
			if hourCount == 1 {
				m.redisClient.Expire(ctx, hourKey, time.Hour)
			}
			if hourCount > int64(m.perHour) {
				http.Error(w, "rate limit exceeded (per hour)", http.StatusTooManyRequests)
				return
			}
		}

		// Add rate limit headers
		w.Header().Set("X-RateLimit-Limit-Minute", strconv.Itoa(m.perMin))
		w.Header().Set("X-RateLimit-Remaining-Minute", strconv.FormatInt(int64(m.perMin)-minCount, 10))
		w.Header().Set("X-RateLimit-Limit-Hour", strconv.Itoa(m.perHour))
		w.Header().Set("X-RateLimit-Remaining-Hour", strconv.FormatInt(int64(m.perHour)-hourCount, 10))

		next.ServeHTTP(w, r)
	})
}

// extractClientIP extracts the real client IP from the request
// It handles various proxy headers and returns a clean IP address
func (m *RateLimitMiddleware) extractClientIP(r *http.Request) string {
	var ip string

	if m.trustProxy {
		// Check X-Real-IP first (set by nginx/other proxies)
		if realIP := r.Header.Get("X-Real-IP"); realIP != "" {
			ip = strings.TrimSpace(realIP)
		}

		// Check X-Forwarded-For if X-Real-IP not set
		// Format: client, proxy1, proxy2 - take the first (leftmost) IP
		if ip == "" {
			if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
				// Take the first IP in the chain (original client)
				parts := strings.Split(forwarded, ",")
				if len(parts) > 0 {
					ip = strings.TrimSpace(parts[0])
				}
			}
		}
	}

	// Fallback to RemoteAddr
	if ip == "" {
		ip = r.RemoteAddr
	}

	// Remove port from IP if present
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}

	// Validate IP format
	if parsedIP := net.ParseIP(ip); parsedIP == nil {
		// Invalid IP, use a safe fallback
		log.Printf("Warning: Invalid client IP '%s', using RemoteAddr", ip)
		if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			ip = host
		} else {
			ip = r.RemoteAddr
		}
	}

	return ip
}

func (m *RateLimitMiddleware) getIdentifier(r *http.Request, clientIP string) string {
	// Try to get user ID from context (if authenticated)
	if userID, ok := r.Context().Value("user_id").(string); ok {
		return "user:" + userID
	}

	// Use the properly extracted client IP
	return "ip:" + clientIP
}
