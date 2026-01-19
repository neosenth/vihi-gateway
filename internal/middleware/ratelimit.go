package middleware

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type RateLimitMiddleware struct {
	redisClient *redis.Client
	keyPrefix   string
	perMin      int
	perHour     int
}

func NewRateLimitMiddleware(redisClient *redis.Client, keyPrefix string, perMin, perHour int) *RateLimitMiddleware {
	return &RateLimitMiddleware{
		redisClient: redisClient,
		keyPrefix:   keyPrefix,
		perMin:      perMin,
		perHour:     perHour,
	}
}

func (m *RateLimitMiddleware) RateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		// Get identifier (user ID or IP)
		identifier := m.getIdentifier(r)

		// Check per-minute limit
		minKey := fmt.Sprintf("ratelimit:%s:min:%s", m.keyPrefix, identifier)
		minCount, err := m.redisClient.Incr(ctx, minKey).Result()
		if err == nil {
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
		if err == nil {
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

func (m *RateLimitMiddleware) getIdentifier(r *http.Request) string {
	// Try to get user ID from context (if authenticated)
	if userID, ok := r.Context().Value("user_id").(string); ok {
		return "user:" + userID
	}

	// Fallback to IP address
	ip := r.RemoteAddr
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		ip = forwarded
	}
	return "ip:" + ip
}
