package health

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// WaitForServices blocks until all provided service URLs are healthy or the timeout is reached.
// It checks the /health endpoint of each service.
func WaitForServices(urls []string, timeout time.Duration) error {
	if len(urls) == 0 {
		return nil
	}

	log.Printf("⏳ Waiting for %d dependencies to be ready: %v", len(urls), urls)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var wg sync.WaitGroup
	errChan := make(chan error, len(urls))

	for _, url := range urls {
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			if err := waitForService(ctx, u); err != nil {
				errChan <- err
			}
		}(url)
	}

	// Wait for all checks to complete or timeout
	wg.Wait()
	close(errChan)

	// Collect errors
	var errors []string
	for err := range errChan {
		errors = append(errors, err.Error())
	}

	if len(errors) > 0 {
		return fmt.Errorf("dependency check failed: %s", strings.Join(errors, "; "))
	}

	log.Println("✅ All dependencies are healthy")
	return nil
}

func waitForService(ctx context.Context, serviceURL string) error {
	// Construct health check URL (assuming /health endpoint)
	healthURL := strings.TrimRight(serviceURL, "/") + "/health"
	client := &http.Client{
		Timeout: 2 * time.Second,
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	// Try immediately first
	if checkHealth(client, healthURL) {
		log.Printf("   ✓ Service ready: %s", serviceURL)
		return nil
	}

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("timeout waiting for %s", serviceURL)
		case <-ticker.C:
			if checkHealth(client, healthURL) {
				log.Printf("   ✓ Service ready: %s", serviceURL)
				return nil
			}
		}
	}
}

func checkHealth(client *http.Client, url string) bool {
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
