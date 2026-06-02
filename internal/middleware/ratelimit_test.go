package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRateLimitExemptPathStillSetsCanonicalClientIP(t *testing.T) {
	m := NewRateLimitMiddleware(nil, "test", 1, 1, true, map[string]bool{
		"/chat.v1.ChatService/MessageStream": true,
	})

	req := httptest.NewRequest(http.MethodPost, "/chat.v1.ChatService/MessageStream", nil)
	req.RemoteAddr = "10.0.0.20:12345"
	req.Header.Set(HeaderClientIP, "1.2.3.4")
	req.Header.Set("X-Forwarded-For", "8.8.8.8, 10.0.0.20")
	rr := httptest.NewRecorder()

	handler := m.RateLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get(HeaderClientIP); got != "8.8.8.8" {
			t.Fatalf("expected canonical client IP to be stamped, got %q", got)
		}
		w.WriteHeader(http.StatusOK)
	}))

	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
}
