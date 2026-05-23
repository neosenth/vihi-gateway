package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"

	"golang.org/x/net/http2"
)

type UserServiceClient struct {
	httpClient *http.Client
	baseURL    string
}

func NewUserServiceClient(baseURL string) *UserServiceClient {
	// Use HTTP/2 transport for h2c support (required for Connect services)
	transport := &http2.Transport{
		AllowHTTP: true,
		DialTLS: func(network, addr string, cfg *tls.Config) (net.Conn, error) {
			return net.Dial(network, addr)
		},
	}

	return &UserServiceClient{
		httpClient: &http.Client{Transport: transport},
		baseURL:    baseURL,
	}
}

// ValidateTokenResult contains the result of token validation
type ValidateTokenResult struct {
	Valid               bool
	UserID              string
	Username            string
	Role                string
	ExpiresAt           int64
	DeletionPending     bool
	DeletionScheduledAt int64
}

func (c *UserServiceClient) ValidateToken(ctx context.Context, token string) (*ValidateTokenResult, error) {
	// Create request body for Connect RPC
	reqBody := map[string]interface{}{
		"token": token,
	}
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	// Make HTTP request to Internal User Service (service-to-service only)
	url := c.baseURL + "/user.v1.InternalUserService/ValidateToken"
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Service-Name", "gateway") // Service header for internal endpoint

	resp, err := c.httpClient.Do(req)
	if err != nil {
		log.Printf("ValidateToken: failed to call user service: %v", err)
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		log.Printf("ValidateToken: user service returned status %d: %s", resp.StatusCode, string(body))
		return nil, fmt.Errorf("user service returned status: %d", resp.StatusCode)
	}

	// Parse Connect RPC response
	// Note: Connect/protobuf encodes int64 as string in JSON
	var connectResp struct {
		Valid               bool   `json:"valid"`
		UserId              string `json:"userId"`
		Username            string `json:"username"`
		Role                string `json:"role"`
		ExpiresAt           string `json:"expiresAt"`
		DeletionPending     bool   `json:"deletionPending"`
		DeletionScheduledAt string `json:"deletionScheduledAt"`
	}

	if err := json.Unmarshal(body, &connectResp); err != nil {
		return nil, err
	}

	// Parse expiresAt from string to int64 (protobuf encodes int64 as string in JSON)
	var expiresAt int64
	if connectResp.ExpiresAt != "" {
		expiresAt, _ = strconv.ParseInt(connectResp.ExpiresAt, 10, 64)
	}
	var deletionScheduledAt int64
	if connectResp.DeletionScheduledAt != "" {
		deletionScheduledAt, _ = strconv.ParseInt(connectResp.DeletionScheduledAt, 10, 64)
	}

	// Default to "user" role if not set (backwards compatibility)
	role := connectResp.Role
	if role == "" {
		role = "user"
	}

	return &ValidateTokenResult{
		Valid:               connectResp.Valid,
		UserID:              connectResp.UserId,
		Username:            connectResp.Username,
		Role:                role,
		ExpiresAt:           expiresAt,
		DeletionPending:     connectResp.DeletionPending,
		DeletionScheduledAt: deletionScheduledAt,
	}, nil
}
