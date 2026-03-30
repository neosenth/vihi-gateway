package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTimingMiddleware_AssignsStreamSessionIDForRealtimeStreams(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{name: "chat", path: "/chat.v1.ChatService/MessageStream"},
		{name: "presence", path: "/user.v1.UserService/PresenceStream"},
		{name: "notifications", path: "/notification.v1.NotificationService/StreamNotifications"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			middleware := NewTimingMiddleware(true)

			var seenStreamID string
			handler := middleware.Timing(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seenStreamID = r.Header.Get(streamSessionHeader)
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(http.MethodPost, tt.path, nil)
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
		})
	}
}
