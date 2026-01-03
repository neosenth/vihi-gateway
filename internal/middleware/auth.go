package middleware

import (
	"context"
	"net/http"
	"strings"

	"vihi-gateway/internal/client"
	"vihi-gateway/internal/config"

	"github.com/golang-jwt/jwt/v5"
)

type AuthMiddleware struct {
	userServiceClient *client.UserServiceClient
	jwtSecret         []byte
}

func NewAuthMiddleware(userServiceClient *client.UserServiceClient, jwtSecret string) *AuthMiddleware {
	return &AuthMiddleware{
		userServiceClient: userServiceClient,
		jwtSecret:         []byte(jwtSecret),
	}
}

func (m *AuthMiddleware) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Check if endpoint is public
		path := r.URL.Path

		// Check if path matches any public endpoint
		if config.IsPublicEndpoint(path) {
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
		valid, userID, err := m.userServiceClient.ValidateToken(ctx, token)
		if err != nil || !valid {
			http.Error(w, "invalid or expired token", http.StatusUnauthorized)
			return
		}

		// Add user ID to context
		ctx = context.WithValue(ctx, "user_id", userID)
		r = r.WithContext(ctx)

		next.ServeHTTP(w, r)
	})
}

func (m *AuthMiddleware) ValidateTokenLocal(tokenString string) (string, error) {
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, jwt.ErrSignatureInvalid
		}
		return m.jwtSecret, nil
	})

	if err != nil {
		return "", err
	}

	if claims, ok := token.Claims.(jwt.MapClaims); ok && token.Valid {
		if userID, ok := claims["user_id"].(string); ok {
			return userID, nil
		}
	}

	return "", jwt.ErrSignatureInvalid
}
