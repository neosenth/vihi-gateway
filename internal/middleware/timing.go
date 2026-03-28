package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"strings"
	"time"
)

const streamSessionHeader = "X-Stream-Session-ID"

// TimingMiddleware logs request duration and metadata
type TimingMiddleware struct {
	enabled bool
}

// NewTimingMiddleware creates a new timing middleware
// When enabled=true, it logs timing information for each request
func NewTimingMiddleware(enabled bool) *TimingMiddleware {
	return &TimingMiddleware{
		enabled: enabled,
	}
}

// responseWriter wraps http.ResponseWriter to capture the status code
type responseWriter struct {
	http.ResponseWriter
	statusCode int
	written    bool
}

func newResponseWriter(w http.ResponseWriter) *responseWriter {
	return &responseWriter{
		ResponseWriter: w,
		statusCode:     http.StatusOK, // Default status code
	}
}

func (rw *responseWriter) WriteHeader(code int) {
	if !rw.written {
		rw.statusCode = code
		rw.written = true
	}
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	if !rw.written {
		rw.written = true
	}
	return rw.ResponseWriter.Write(b)
}

// Flush implements http.Flusher for streaming support
func (rw *responseWriter) Flush() {
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Timing wraps the handler and logs request timing information
func (m *TimingMiddleware) Timing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip timing for health check endpoints to reduce log noise
		if r.URL.Path == "/health" || r.URL.Path == "/ready" {
			next.ServeHTTP(w, r)
			return
		}

		if !m.enabled {
			next.ServeHTTP(w, r)
			return
		}

		if isChatMessageStreamPath(r.URL.Path) {
			ensureStreamSessionID(r)
		}

		start := time.Now()

		// Wrap response writer to capture status code
		wrapped := newResponseWriter(w)

		// Process request
		next.ServeHTTP(wrapped, r)

		// Calculate duration
		duration := time.Since(start)

		// Extract service name from path (e.g., /package.Service/Method -> package.Service)
		serviceName := extractServiceName(r.URL.Path)

		// Get user ID from context if authenticated
		userID := ""
		if uid, ok := r.Context().Value("user_id").(string); ok {
			userID = uid
		}

		// Build log message
		logMsg := buildLogMessage(r.Method, r.URL.Path, serviceName, wrapped.statusCode, duration, userID)
		if streamID := streamSessionIDFromRequest(r); streamID != "" {
			logMsg += " | stream_session=" + streamID
		}
		log.Println(logMsg)
	})
}

// extractServiceName extracts the service name from a Connect/gRPC path
// Path format: /package.Service/Method -> returns "package.Service"
func extractServiceName(path string) string {
	// Remove leading slash
	path = strings.TrimPrefix(path, "/")

	// Split by slash - first part is package.Service, second is Method
	parts := strings.SplitN(path, "/", 2)
	if len(parts) >= 1 && parts[0] != "" {
		return parts[0]
	}

	return "unknown"
}

// buildLogMessage creates a formatted log message for request timing
func buildLogMessage(method, path, service string, status int, duration time.Duration, userID string) string {
	// Format duration in a human-readable way
	durationStr := formatDuration(duration)

	// Base message
	msg := "[REQUEST] " + method + " " + path + " | service=" + service + " | status=" + statusString(status) + " | duration=" + durationStr

	// Add user ID if present
	if userID != "" {
		msg += " | user=" + userID
	}

	return msg
}

func streamSessionIDFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.Header.Get(streamSessionHeader))
}

func isChatMessageStreamPath(path string) bool {
	return strings.TrimSpace(path) == "/chat.v1.ChatService/MessageStream"
}

func ensureStreamSessionID(r *http.Request) string {
	if r == nil {
		return ""
	}
	if streamID := streamSessionIDFromRequest(r); streamID != "" {
		return streamID
	}
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	streamID := hex.EncodeToString(raw[:])
	r.Header.Set(streamSessionHeader, streamID)
	return streamID
}

// formatDuration formats duration in a readable way
func formatDuration(d time.Duration) string {
	if d < time.Millisecond {
		return d.Round(time.Microsecond).String()
	}
	if d < time.Second {
		return d.Round(100 * time.Microsecond).String()
	}
	return d.Round(time.Millisecond).String()
}

// statusString returns status code as string
func statusString(code int) string {
	return http.StatusText(code) + " (" + itoa(code) + ")"
}

// itoa converts int to string without importing strconv
func itoa(i int) string {
	if i == 0 {
		return "0"
	}

	negative := i < 0
	if negative {
		i = -i
	}

	var buf [20]byte
	pos := len(buf)

	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}

	if negative {
		pos--
		buf[pos] = '-'
	}

	return string(buf[pos:])
}
