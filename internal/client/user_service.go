package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type UserServiceClient struct {
	httpClient *http.Client
	baseURL    string
}

func NewUserServiceClient(baseURL string) *UserServiceClient {
	return &UserServiceClient{
		httpClient: &http.Client{},
		baseURL:    baseURL,
	}
}

// ValidateTokenResult contains the result of token validation
type ValidateTokenResult struct {
	Valid     bool
	UserID    string
	Username  string
	ExpiresAt int64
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

	// Make HTTP request to User Service
	url := c.baseURL + "/user.v1.UserService/ValidateToken"
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("user service returned status: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	// Parse Connect RPC response
	var connectResp struct {
		Valid     bool   `json:"valid"`
		UserId    string `json:"userId"`
		Username  string `json:"username"`
		ExpiresAt int64  `json:"expiresAt"`
	}

	if err := json.Unmarshal(body, &connectResp); err != nil {
		return nil, err
	}

	return &ValidateTokenResult{
		Valid:     connectResp.Valid,
		UserID:    connectResp.UserId,
		Username:  connectResp.Username,
		ExpiresAt: connectResp.ExpiresAt,
	}, nil
}
