package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"vihi-gateway/internal/config"
)

func TestAuthenticate_MachineEndpoint_WithValidMachineJWT(t *testing.T) {
	cfg := &config.Config{
		ServiceJWTSecret:   "test-secret",
		ServiceJWTIssuer:   "issuer-a",
		ServiceJWTAudience: "aud-a",
		MachineEndpoints: map[string]bool{
			"/video.v1.InternalVideoService/UpdateVideoStatus": true,
		},
		PublicEndpoints: map[string]bool{},
	}
	m := NewAuthMiddleware(nil, cfg)

	machineJWT := signMachineJWT(t, "test-secret", "issuer-a", "aud-a", "lambda-video", "video-orchestrator")
	req := httptest.NewRequest(http.MethodPost, "/video.v1.InternalVideoService/UpdateVideoStatus", nil)
	req.Header.Set("Authorization", "Bearer "+machineJWT)

	rr := httptest.NewRecorder()
	called := false
	handler := m.Authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if got := r.Header.Get(HeaderServiceName); got != "video-orchestrator" {
			t.Fatalf("expected %s header to be set, got %q", HeaderServiceName, got)
		}
		w.WriteHeader(http.StatusOK)
	}))

	handler.ServeHTTP(rr, req)
	if !called {
		t.Fatal("expected next handler to be called")
	}
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
}

func TestAuthenticate_MachineEndpoint_WithInvalidMachineJWT(t *testing.T) {
	cfg := &config.Config{
		ServiceJWTSecret:   "test-secret",
		ServiceJWTIssuer:   "issuer-a",
		ServiceJWTAudience: "aud-a",
		MachineEndpoints: map[string]bool{
			"/video.v1.InternalVideoService/UpdateVideoStatus": true,
		},
		PublicEndpoints: map[string]bool{},
	}
	m := NewAuthMiddleware(nil, cfg)

	machineJWT := signMachineJWT(t, "wrong-secret", "issuer-a", "aud-a", "lambda-video", "video-orchestrator")
	req := httptest.NewRequest(http.MethodPost, "/video.v1.InternalVideoService/UpdateVideoStatus", nil)
	req.Header.Set("Authorization", "Bearer "+machineJWT)

	rr := httptest.NewRecorder()
	handler := m.Authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("next handler should not be called")
	}))

	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}
}

func TestAuthenticate_ClearsSpoofedTrustedHeadersOnPublicEndpoint(t *testing.T) {
	cfg := &config.Config{
		PublicEndpoints: map[string]bool{
			"/user.v1.UserService/Register": true,
		},
		MachineEndpoints: map[string]bool{},
	}
	m := NewAuthMiddleware(nil, cfg)

	req := httptest.NewRequest(http.MethodPost, "/user.v1.UserService/Register", nil)
	req.Header.Set(HeaderClientIP, "1.2.3.4")
	req.Header.Set(HeaderAuthenticated, "true")
	req.Header.Set(HeaderUserID, "spoofed-user")
	req.Header.Set(HeaderGeoCity, "Spoofed")

	rr := httptest.NewRecorder()
	handler := m.Authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, header := range []string{HeaderClientIP, HeaderAuthenticated, HeaderUserID, HeaderGeoCity} {
			if got := r.Header.Get(header); got != "" {
				t.Fatalf("expected %s to be stripped, got %q", header, got)
			}
		}
		w.WriteHeader(http.StatusOK)
	}))

	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
}

func TestIsDeletionPendingAllowedPath(t *testing.T) {
	allowed := []string{
		"/user.v1.UserService/GetMe",
		"/user.v1.UserService/CancelAccountDeletion",
		"/user.v1.UserService/Logout",
	}
	for _, path := range allowed {
		t.Run(path, func(t *testing.T) {
			if !isDeletionPendingAllowedPath(path) {
				t.Fatalf("expected %s to be allowed", path)
			}
		})
	}

	blocked := []string{
		"/feed.v1.FeedService/GetFeed",
		"/user.v1.UserService/RefreshToken",
		"/user.v1.UserService/UpdateUser",
		"/chat.v1.ChatService/SendMessage",
	}
	for _, path := range blocked {
		t.Run(path, func(t *testing.T) {
			if isDeletionPendingAllowedPath(path) {
				t.Fatalf("expected %s to be blocked", path)
			}
		})
	}
}

func signMachineJWT(t *testing.T, secret, issuer, audience, subject, serviceName string) string {
	t.Helper()

	claims := jwt.MapClaims{
		"iss":          issuer,
		"aud":          audience,
		"sub":          subject,
		"service_name": serviceName,
		"iat":          time.Now().Unix(),
		"exp":          time.Now().Add(5 * time.Minute).Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("failed to sign token: %v", err)
	}
	return signed
}
