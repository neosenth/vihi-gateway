package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTimingMiddleware_AssignsStreamSessionIDForMessageStream(t *testing.T) {
	middleware := NewTimingMiddleware(true)

	var seenStreamID string
	handler := middleware.Timing(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenStreamID = r.Header.Get(streamSessionHeader)
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodPost, "/chat.v1.ChatService/MessageStream", nil)
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	if seenStreamID == "" {
		t.Fatalf("expected timing middleware to stamp a stream session id")
	}
	if req.Header.Get(streamSessionHeader) != seenStreamID {
		t.Fatalf("expected stamped stream session id to remain on request")
	}
}
