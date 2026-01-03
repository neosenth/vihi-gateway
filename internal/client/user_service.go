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

func (c *UserServiceClient) ValidateToken(ctx context.Context, token string) (bool, string, error) {
	// Create request body for Connect RPC
	reqBody := map[string]interface{}{
		"token": token,
	}
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return false, "", err
	}

	// Make HTTP request to User Service
	url := c.baseURL + "/user.v1.UserService/ValidateToken"
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return false, "", err
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return false, "", fmt.Errorf("user service returned status: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, "", err
	}

	// Parse Connect RPC response
	var connectResp struct {
		Valid     bool   `json:"valid"`
		UserId    string `json:"userId"`
		ExpiresAt int64  `json:"expiresAt"`
	}

	if err := json.Unmarshal(body, &connectResp); err != nil {
		return false, "", err
	}

	return connectResp.Valid, connectResp.UserId, nil
}
