package gateway

import (
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"

	"connectrpc.com/grpcreflect"
	"golang.org/x/net/http2"
)

// noErrorStreamBody wraps a request body and treats HTTP/2 "stream error: ... NO_ERROR"
// as io.EOF so the reverse proxy body copy completes without logging an error when
// the client closes the stream gracefully (e.g. bidirectional stream reconnect or app background).
type noErrorStreamBody struct {
	io.ReadCloser
}

func (b *noErrorStreamBody) Read(p []byte) (n int, err error) {
	n, err = b.ReadCloser.Read(p)
	if err != nil && err != io.EOF && isStreamNoError(err) {
		return n, io.EOF
	}
	return n, err
}

func isStreamNoError(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "stream error") && strings.Contains(s, "NO_ERROR")
}

// Gateway manages service discovery and reverse proxying to backends
type Gateway struct {
	serviceNames             []string                          // List of registered service names
	serviceToURL             map[string]string                 // Maps service name to backend URL
	proxies                  map[string]*httputil.ReverseProxy // Reverse proxy per backend URL
	debugLogging             bool                              // Enable detailed debug logging
	allowedInternalEndpoints map[string]bool
}

// NewGateway creates a new gateway with static service registration.
// serviceURLByKey should contain SERVICE_URL_* values keyed by suffix (e.g. USER, AI).
func NewGateway(serviceURLByKey map[string]string, debugLogging bool, allowedInternalEndpoints map[string]bool) (*Gateway, error) {
	// Create HTTP/2 transport for backend connections
	transport := &http2.Transport{
		AllowHTTP: true,
		DialTLS: func(network, addr string, cfg *tls.Config) (net.Conn, error) {
			return net.Dial(network, addr)
		},
	}

	var serviceNames []string
	serviceToURL := make(map[string]string)
	proxies := make(map[string]*httputil.ReverseProxy)

	routes := StaticServiceRoutes()
	activeServiceNames := make([]string, 0, len(routes))
	skippedServices := make([]string, 0)
	configuredServiceCount := 0

	for _, route := range routes {
		serviceURL := strings.TrimSpace(serviceURLByKey[route.EnvKey])
		if serviceURL == "" {
			skippedServices = append(skippedServices, route.ServiceName+" (missing SERVICE_URL_"+route.EnvKey+")")
			continue
		}
		configuredServiceCount++

		serviceToURL[route.ServiceName] = serviceURL
		serviceNames = append(serviceNames, route.ServiceName)
		activeServiceNames = append(activeServiceNames, route.ServiceName)

		if _, exists := proxies[serviceURL]; !exists {
			proxy, err := createReverseProxy(serviceURL, transport)
			if err != nil {
				return nil, fmt.Errorf("failed to create proxy for %s (%s): %w", route.ServiceName, serviceURL, err)
			}
			proxies[serviceURL] = proxy
		}
	}

	sort.Strings(activeServiceNames)
	sort.Strings(skippedServices)
	log.Printf(
		"Gateway static catalog: total=%d configured=%d active=%d skipped=%d",
		len(routes),
		configuredServiceCount,
		len(serviceNames),
		len(skippedServices),
	)
	if len(activeServiceNames) > 0 {
		log.Printf("Gateway active services: %s", strings.Join(activeServiceNames, ", "))
	}
	if len(skippedServices) > 0 {
		log.Printf("Gateway skipped services: %s", strings.Join(skippedServices, ", "))
	}

	// Allowlisted internal endpoints are intentionally routable for machine callbacks.
	// They are never added to reflection-discovered serviceNames.
	for endpoint := range allowedInternalEndpoints {
		internalService := extractServiceName(endpoint)
		if internalService == "" || !isInternalService(internalService) {
			continue
		}
		if _, exists := serviceToURL[internalService]; exists {
			continue
		}

		publicService := strings.Replace(internalService, ".Internal", ".", 1)
		if backendURL, ok := serviceToURL[publicService]; ok {
			serviceToURL[internalService] = backendURL
		}
	}

	return &Gateway{
		serviceNames:             serviceNames,
		serviceToURL:             serviceToURL,
		proxies:                  proxies,
		debugLogging:             debugLogging,
		allowedInternalEndpoints: allowedInternalEndpoints,
	}, nil
}

// createReverseProxy creates a reverse proxy for a backend URL
func createReverseProxy(backendURL string, transport http.RoundTripper) (*httputil.ReverseProxy, error) {
	target, err := url.Parse(backendURL)
	if err != nil {
		return nil, fmt.Errorf("invalid backend URL: %w", err)
	}

	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = target.Scheme
			req.URL.Host = target.Host
			req.Host = target.Host

			// Treat HTTP/2 graceful stream close (NO_ERROR) as EOF so proxy doesn't log "read error during body copy"
			if req.Body != nil {
				req.Body = &noErrorStreamBody{ReadCloser: req.Body}
			}

			// Preserve X-Client-IP set by rate limit middleware (this is the real client IP)
			// This header is trusted by downstream services as it's set by the gateway
			// The X-Client-IP header should already be set by the rate limit middleware

			// Add standard forwarded headers for compatibility
			if req.Header.Get("X-Forwarded-Proto") == "" {
				// Use https if originally received over TLS, otherwise match target
				if req.TLS != nil {
					req.Header.Set("X-Forwarded-Proto", "https")
				} else {
					req.Header.Set("X-Forwarded-Proto", target.Scheme)
				}
			}
			if req.Header.Get("X-Forwarded-Host") == "" {
				req.Header.Set("X-Forwarded-Host", req.Host)
			}

			// Append to X-Forwarded-For chain (preserve existing chain)
			// The first IP in this chain is the original client (set by upstream proxy/LB)
			// We append the immediate client (RemoteAddr) to track the full path
			clientIP := req.RemoteAddr
			if host, _, err := net.SplitHostPort(clientIP); err == nil {
				clientIP = host
			}
			if existing := req.Header.Get("X-Forwarded-For"); existing != "" {
				req.Header.Set("X-Forwarded-For", existing+", "+clientIP)
			} else {
				req.Header.Set("X-Forwarded-For", clientIP)
			}
		},
		Transport: transport,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("Proxy error for %s: %v", r.URL.Path, err)
			http.Error(w, fmt.Sprintf("proxy error: %v", err), http.StatusBadGateway)
		},
		// Flush immediately for streaming support
		FlushInterval: -1,
		ModifyResponse: func(resp *http.Response) error {
			// Remove any internal headers that shouldn't be exposed to clients
			// (these are set by downstream services for internal use)
			resp.Header.Del("X-Service-Name")
			return nil
		},
	}

	return proxy, nil
}

// Handler returns the HTTP handler for the gateway
// This is a simple reverse proxy that routes based on the request path
func (g *Gateway) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Extract service name from path
		// Connect/gRPC paths look like: /package.Service/Method
		path := r.URL.Path

		// Check if this is an internal-only endpoint
		if g.isInternalEndpoint(path) && !g.isAllowedInternalEndpoint(path) {
			http.Error(w, "endpoint not available", http.StatusNotFound)
			return
		}

		serviceName := extractServiceName(path)

		if serviceName == "" {
			http.Error(w, "invalid request path", http.StatusBadRequest)
			return
		}

		// Find the backend URL for this service
		backendURL, exists := g.serviceToURL[serviceName]
		if !exists {
			http.Error(w, fmt.Sprintf("service not found: %s", serviceName), http.StatusNotFound)
			return
		}

		// Get the proxy for this backend
		proxy, exists := g.proxies[backendURL]
		if !exists {
			http.Error(w, "backend not configured", http.StatusInternalServerError)
			return
		}

		// Proxy the request
		if g.debugLogging {
			log.Printf("[DEBUG] Proxying request %s -> %s (%s)", path, backendURL, serviceName)
		}
		proxy.ServeHTTP(w, r)
	})
}

func (g *Gateway) isAllowedInternalEndpoint(path string) bool {
	path = strings.TrimSuffix(path, "/")

	if g.allowedInternalEndpoints[path] {
		return true
	}
	if !strings.HasPrefix(path, "/") && g.allowedInternalEndpoints["/"+path] {
		return true
	}
	return false
}

// isInternalEndpoint checks if a path matches any internal endpoint
func (g *Gateway) isInternalEndpoint(path string) bool {
	// Normalize path
	path = strings.TrimSuffix(path, "/")

	// Extract service name and check if it has Internal prefix
	serviceName := extractServiceName(path)
	if serviceName != "" && isInternalService(serviceName) {
		return true
	}

	return false
}

// isInternalService checks if a service name indicates an internal service
// e.g. "video.v1.InternalVideoService" -> true
func isInternalService(fullServiceName string) bool {
	parts := strings.Split(fullServiceName, ".")
	if len(parts) == 0 {
		return false
	}
	serviceSimpleName := parts[len(parts)-1]
	return strings.HasPrefix(serviceSimpleName, "Internal")
}

// extractServiceName extracts the service name from a Connect/gRPC path
// Path format: /package.name.ServiceName/MethodName
func extractServiceName(path string) string {
	// Remove leading slash
	path = strings.TrimPrefix(path, "/")

	// Split by /
	parts := strings.SplitN(path, "/", 2)
	if len(parts) < 1 {
		return ""
	}

	return parts[0]
}

// ServiceNames returns all discovered service names (for reflection)
func (g *Gateway) ServiceNames() []string {
	return g.serviceNames
}

// ReflectionHandler returns an HTTP handler for gRPC/Connect reflection
// that exposes all discovered services through a unified reflection endpoint
// Internal RPCs are filtered out from reflection using a filtered reflector
func (g *Gateway) ReflectionHandler() (string, http.Handler) {
	reflector := NewFilteredReflector(g.serviceNames)
	return grpcreflect.NewHandlerV1(reflector)
}

// ReflectionHandlerV1Alpha returns the v1alpha reflection handler
// Internal RPCs are filtered out from reflection using a filtered reflector
func (g *Gateway) ReflectionHandlerV1Alpha() (string, http.Handler) {
	reflector := NewFilteredReflector(g.serviceNames)
	return grpcreflect.NewHandlerV1Alpha(reflector)
}
