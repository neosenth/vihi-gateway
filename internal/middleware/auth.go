package middleware

import (
	"context"
	"log"
	"net/http"
	"strings"

	"vihi-gateway/internal/client"
	"vihi-gateway/internal/config"
)

// Headers to pass to downstream services after authentication.
// Downstream services must use X-User-ID as the canonical identity; X-User-Username is for display only (see docs/USER_ID_AS_IDENTIFIER.md).
const (
	HeaderUserID        = "X-User-ID"
	HeaderUserUsername  = "X-User-Username"
	HeaderUserRole      = "X-User-Role"
	HeaderAuthenticated = "X-Authenticated"
)

type AuthMiddleware struct {
	userServiceClient *client.UserServiceClient
	cfg               *config.Config
}

// NewAuthMiddleware creates an auth middleware that validates tokens via user-service RPC
// Note: All JWT validation is done by the user-service, not locally in the gateway
func NewAuthMiddleware(userServiceClient *client.UserServiceClient, cfg *config.Config) *AuthMiddleware {
	return &AuthMiddleware{
		userServiceClient: userServiceClient,
		cfg:               cfg,
	}
}

func (m *AuthMiddleware) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Check if endpoint is public
		path := r.URL.Path

		// Check if path matches any public endpoint
		if m.cfg.IsPublicEndpoint(path) {
			next.ServeHTTP(w, r)
			return
		}

		// Extract token from Authorization header
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			http.Error(w, "missing authorization header", http.StatusUnauthorized)
			return
		}

		parts := strings.Split(authHeader, " ")
		if len(parts) != 2 || parts[0] != "Bearer" {
			http.Error(w, "invalid authorization header format", http.StatusUnauthorized)
			return
		}

		token := parts[1]

		// Validate token via User Service
		ctx := r.Context()
		result, err := m.userServiceClient.ValidateToken(ctx, token)
		if err != nil {
			log.Printf("Auth: ValidateToken error: %v", err)
			http.Error(w, "invalid or expired token", http.StatusUnauthorized)
			return
		}
		if !result.Valid {
			log.Printf("Auth: Token not valid for user %s", result.UserID)
			http.Error(w, "invalid or expired token", http.StatusUnauthorized)
			return
		}
		log.Printf("Auth: Token valid for user %s (%s)", result.UserID, result.Username)

		// Add user info to context (for gateway's internal use)
		ctx = context.WithValue(ctx, "user_id", result.UserID)
		ctx = context.WithValue(ctx, "username", result.Username)
		ctx = context.WithValue(ctx, "role", result.Role)
		r = r.WithContext(ctx)

		// Add authentication headers for downstream services
		// These headers are trusted by downstream services since
		// they can only be set by the gateway after token validation
		r.Header.Set(HeaderUserID, result.UserID)
		r.Header.Set(HeaderUserUsername, result.Username)
		r.Header.Set(HeaderUserRole, result.Role)
		r.Header.Set(HeaderAuthenticated, "true")

		next.ServeHTTP(w, r)
	})
}
