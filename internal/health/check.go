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

// ReadyHandler returns an http.HandlerFunc for readiness probes.
// It returns 200 only if getServiceNames() is non-empty and at least one backend from backendURLs is reachable.
// checkTimeout is the max duration for backend reachability checks.
func ReadyHandler(getServiceNames func() []string, backendURLs []string, checkTimeout time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(getServiceNames()) == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte("no services discovered"))
			return
		}
		if len(backendURLs) > 0 && !CheckBackendsReachable(backendURLs, checkTimeout) {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte("no backend reachable"))
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	}
}

// CheckBackendsReachable returns true if at least one of the given backend URLs
// responds with 200 on GET {url}/health within the given timeout.
func CheckBackendsReachable(backendURLs []string, timeout time.Duration) bool {
	if len(backendURLs) == 0 {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second}
	var wg sync.WaitGroup
	ok := make(chan struct{}, 1)
	done := make(chan struct{})
	for _, u := range backendURLs {
		healthURL := strings.TrimRight(u, "/") + "/health"
		wg.Add(1)
		go func(url string) {
			defer wg.Done()
			if ctx.Err() != nil {
				return
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return
			}
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				select {
				case ok <- struct{}{}:
				default:
				}
			}
		}(healthURL)
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-ctx.Done():
		return false
	case <-ok:
		return true
	case <-done:
		return false
	}
}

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
