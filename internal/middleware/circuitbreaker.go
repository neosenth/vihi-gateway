package middleware

import (
	"bufio"
	"net"
	"net/http"
	"sync"
	"time"
)

type CircuitState int

const (
	CircuitClosed CircuitState = iota
	CircuitOpen
	CircuitHalfOpen
)

type CircuitBreaker struct {
	mu               sync.RWMutex
	state            CircuitState
	failureCount     int
	successCount     int
	lastFailureTime  time.Time
	threshold        int
	timeout          time.Duration
	halfOpenMaxCalls int
}

type CircuitBreakerMiddleware struct {
	breakers  map[string]*CircuitBreaker
	mu        sync.RWMutex
	threshold int
	timeout   time.Duration
}

func NewCircuitBreakerMiddleware(threshold int, timeout time.Duration) *CircuitBreakerMiddleware {
	return &CircuitBreakerMiddleware{
		breakers:  make(map[string]*CircuitBreaker),
		threshold: threshold,
		timeout:   timeout,
	}
}

func (m *CircuitBreakerMiddleware) getBreaker(service string) *CircuitBreaker {
	m.mu.RLock()
	breaker, exists := m.breakers[service]
	m.mu.RUnlock()

	if !exists {
		m.mu.Lock()
		breaker = &CircuitBreaker{
			state:            CircuitClosed,
			threshold:        m.threshold,
			timeout:          m.timeout,
			halfOpenMaxCalls: 3,
		}
		m.breakers[service] = breaker
		m.mu.Unlock()
	}

	return breaker
}

func (m *CircuitBreakerMiddleware) CircuitBreak(service string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			breaker := m.getBreaker(service)

			breaker.mu.RLock()
			state := breaker.state
			breaker.mu.RUnlock()

			// Check if circuit is open
			if state == CircuitOpen {
				breaker.mu.Lock()
				// Check if timeout has passed
				if time.Since(breaker.lastFailureTime) > breaker.timeout {
					breaker.state = CircuitHalfOpen
					breaker.successCount = 0
				} else {
					breaker.mu.Unlock()
					http.Error(w, "service unavailable (circuit breaker open)", http.StatusServiceUnavailable)
					return
				}
				breaker.mu.Unlock()
			}

			// Create response recorder to capture status
			recorder := &responseRecorder{ResponseWriter: w, statusCode: http.StatusOK}

			// Call next handler
			next.ServeHTTP(recorder, r)

			// Update circuit breaker based on response
			breaker.mu.Lock()
			defer breaker.mu.Unlock()

			if recorder.statusCode >= 500 {
				// Server error - increment failure count
				breaker.failureCount++
				breaker.lastFailureTime = time.Now()

				if breaker.state == CircuitHalfOpen {
					// Failed in half-open, go back to open
					breaker.state = CircuitOpen
					breaker.failureCount = 0
				} else if breaker.failureCount >= breaker.threshold {
					// Too many failures, open circuit
					breaker.state = CircuitOpen
				}
			} else {
				// Success - reset failure count
				breaker.failureCount = 0

				if breaker.state == CircuitHalfOpen {
					breaker.successCount++
					if breaker.successCount >= breaker.halfOpenMaxCalls {
						breaker.state = CircuitClosed
						breaker.successCount = 0
					}
				}
			}
		})
	}
}

type responseRecorder struct {
	http.ResponseWriter
	statusCode  int
	wroteHeader bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.statusCode = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(b)
}

// Flush implements http.Flusher for HTTP/2 streaming support
func (r *responseRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Hijack implements http.Hijacker for connection upgrades
func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hijacker, ok := r.ResponseWriter.(http.Hijacker); ok {
		return hijacker.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

// Push implements http.Pusher for HTTP/2 server push
func (r *responseRecorder) Push(target string, opts *http.PushOptions) error {
	if pusher, ok := r.ResponseWriter.(http.Pusher); ok {
		return pusher.Push(target, opts)
	}
	return http.ErrNotSupported
}

// Unwrap returns the underlying ResponseWriter (for http.ResponseController)
func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
