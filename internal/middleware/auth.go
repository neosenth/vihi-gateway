package middleware

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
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
	HeaderServiceName   = "X-Service-Name"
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
		// Prevent client header spoofing of trusted downstream identity headers.
		clearTrustedHeaders(r)

		// Check if endpoint is public
		path := r.URL.Path

		// Check if path matches any public endpoint
		if m.cfg.IsPublicEndpoint(path) {
			next.ServeHTTP(w, r)
			return
		}

		// Machine endpoints are authenticated by machine JWT, not end-user token validation.
		if m.cfg.IsMachineEndpoint(path) {
			subject, serviceName, err := m.validateServiceJWT(r)
			if err != nil {
				http.Error(w, "invalid machine JWT", http.StatusUnauthorized)
				return
			}

			ctx := context.WithValue(r.Context(), "service_subject", subject)
			r = r.WithContext(ctx)
			r.Header.Set(HeaderServiceName, serviceName)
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
		if result.DeletionPending && !isDeletionPendingAllowedPath(path) {
			log.Printf("Auth: blocked deletion-pending user %s on %s", result.UserID, path)
			http.Error(w, "account deletion pending", http.StatusForbidden)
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

func isDeletionPendingAllowedPath(path string) bool {
	switch path {
	case "/user.v1.UserService/GetMe",
		"/user.v1.UserService/CancelAccountDeletion",
		"/user.v1.UserService/Logout":
		return true
	default:
		return false
	}
}

type machineJWTClaims struct {
	ServiceName string `json:"service_name,omitempty"`
	jwt.RegisteredClaims
}

func (m *AuthMiddleware) validateServiceJWT(r *http.Request) (subject string, serviceName string, err error) {
	if m.cfg.ServiceJWTSecret == "" {
		return "", "", errors.New("service jwt secret is not configured")
	}

	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		return "", "", errors.New("missing authorization header")
	}

	parts := strings.Split(authHeader, " ")
	if len(parts) != 2 || parts[0] != "Bearer" {
		return "", "", errors.New("invalid authorization header format")
	}

	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithAudience(m.cfg.ServiceJWTAudience),
		jwt.WithIssuer(m.cfg.ServiceJWTIssuer),
		jwt.WithLeeway(30*time.Second),
	)

	claims := &machineJWTClaims{}
	token, parseErr := parser.ParseWithClaims(parts[1], claims, func(token *jwt.Token) (interface{}, error) {
		return []byte(m.cfg.ServiceJWTSecret), nil
	})
	if parseErr != nil || !token.Valid {
		return "", "", errors.New("token is invalid")
	}

	subject = strings.TrimSpace(claims.Subject)
	if subject == "" {
		return "", "", errors.New("machine JWT subject is required")
	}

	serviceName = strings.TrimSpace(claims.ServiceName)
	if serviceName == "" {
		serviceName = subject
	}

	return subject, serviceName, nil
}

func clearTrustedHeaders(r *http.Request) {
	for _, h := range []string{
		HeaderClientIP,
		HeaderUserID,
		HeaderUserUsername,
		HeaderUserRole,
		HeaderAuthenticated,
		HeaderServiceName,
	} {
		r.Header.Del(h)
	}
	StripGeoHeaders(r.Header)
}
