package gateway

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"golang.org/x/net/http2"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// noErrorStreamBody wraps a request body and treats HTTP/2 "stream error: ... NO_ERROR"
// as io.EOF so the reverse proxy body copy completes without logging an error when
// the client closes the stream gracefully (e.g. bidi stream reconnect or app background).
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
	httpClient      connect.HTTPClient
	serviceNames    []string                          // List of all discovered service names
	serviceDescs    []protoreflect.ServiceDescriptor  // List of all service descriptors
	fileDescriptors []protoreflect.FileDescriptor     // List of all file descriptors for reflection
	serviceToURL    map[string]string                 // Maps service name to backend URL
	proxies         map[string]*httputil.ReverseProxy // Reverse proxy per backend URL
	debugLogging    bool                              // Enable detailed debug logging
}

// NewGateway creates a new gateway with dynamic service discovery from multiple backends
// serviceURLs is a slice of backend service URLs to discover services from
func NewGateway(serviceURLs []string, debugLogging bool) (*Gateway, error) {
	if len(serviceURLs) == 0 {
		return nil, fmt.Errorf("no service URLs provided")
	}

	// Create HTTP/2 transport for backend connections
	transport := &http2.Transport{
		AllowHTTP: true,
		DialTLS: func(network, addr string, cfg *tls.Config) (net.Conn, error) {
			return net.Dial(network, addr)
		},
	}

	// No Timeout on client so ReverseProxy can keep streaming (bidi) connections open.
	// Without this, MessageStream and other long-lived streams would close after 30s.
	httpClient := &http.Client{
		Transport: transport,
	}

	var allServiceNames []string
	var allServiceDescs []protoreflect.ServiceDescriptor
	var allFileDescs []protoreflect.FileDescriptor
	serviceToURL := make(map[string]string)
	proxies := make(map[string]*httputil.ReverseProxy)
	seenFiles := make(map[string]bool)
	registeredFiles := make(map[string]bool)

	// Discover services from each backend URL
	for _, serviceURL := range serviceURLs {
		log.Printf("Discovering services from: %s", serviceURL)

		// Create reflection client using Connect protocol
		reflectClient := grpcreflect.NewClient(httpClient, serviceURL)

		// Discover services using reflection
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		stream := reflectClient.NewStream(ctx)

		// List all services from this backend
		services, err := stream.ListServices()
		if err != nil {
			if err.Error() == "unknown: HTTP status 505 HTTP Version Not Supported" {
				log.Printf("ERROR: Reflection endpoint at %s requires HTTP/2 support.", serviceURL)
				log.Printf("The backend service needs to be configured with h2c (HTTP/2 Cleartext).")
			}
			log.Printf("Warning: Failed to list services from %s: %v", serviceURL, err)
			stream.Close()
			cancel()
			continue
		}

		log.Printf("Discovered %d service(s) from %s", len(services), serviceURL)

		// Create reverse proxy for this backend (if not already created)
		if _, exists := proxies[serviceURL]; !exists {
			proxy, err := createReverseProxy(serviceURL, transport)
			if err != nil {
				log.Printf("Warning: Failed to create proxy for %s: %v", serviceURL, err)
				stream.Close()
				cancel()
				continue
			}
			proxies[serviceURL] = proxy
		}

		// For each service, record the mapping
		for _, serviceName := range services {
			serviceNameStr := string(serviceName)

			// Automatic filtering: Ignore any service starting with "Internal"
			// This matches services like "video.v1.InternalVideoService"
			if isInternalService(serviceNameStr) {
				log.Printf("Security: Ignoring internal service from gateway and reflection: %s", serviceNameStr)
				continue
			}

			// Map service to backend URL
			serviceToURL[serviceNameStr] = serviceURL
			allServiceNames = append(allServiceNames, serviceNameStr)

			// Get file descriptor for reflection
			files, err := stream.FileContainingSymbol(serviceName)
			if err != nil {
				log.Printf("Warning: Failed to get file for service %s: %v", serviceName, err)
				continue
			}

			if len(files) == 0 {
				continue
			}

			// Create resolver for dependencies
			resolver := &reflectionResolver{stream: stream}

			// Parse file descriptor
			fileDesc, err := protodesc.NewFile(files[0], resolver)
			if err != nil {
				log.Printf("Warning: Failed to parse file descriptor for %s: %v", serviceName, err)
				continue
			}

			// Find service descriptor
			var serviceDesc protoreflect.ServiceDescriptor
			fileServices := fileDesc.Services()
			for i := 0; i < fileServices.Len(); i++ {
				svc := fileServices.Get(i)
				if string(svc.FullName()) == serviceNameStr {
					serviceDesc = svc
					break
				}
			}

			if serviceDesc != nil {
				allServiceDescs = append(allServiceDescs, serviceDesc)
			}

			// Store file descriptor for reflection
			filePath := string(fileDesc.Path())
			if !seenFiles[filePath] {
				seenFiles[filePath] = true
				allFileDescs = append(allFileDescs, fileDesc)
				registerFileDescriptor(fileDesc, registeredFiles)
			}

			log.Printf("Registered service: %s -> %s", serviceName, serviceURL)
		}

		stream.Close()
		cancel()
	}

	if len(allServiceNames) == 0 {
		return nil, fmt.Errorf("no services discovered from any backend (checked %d backend(s))", len(serviceURLs))
	}

	log.Printf("Total: Discovered %d service(s) from %d backend(s)", len(allServiceNames), len(serviceURLs))

	return &Gateway{
		httpClient:      httpClient,
		serviceNames:    allServiceNames,
		serviceDescs:    allServiceDescs,
		fileDescriptors: allFileDescs,
		serviceToURL:    serviceToURL,
		proxies:         proxies,
		debugLogging:    debugLogging,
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
		if g.isInternalEndpoint(path) {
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

// registerFileDescriptor recursively registers a file descriptor and all its dependencies
func registerFileDescriptor(fd protoreflect.FileDescriptor, registered map[string]bool) {
	path := string(fd.Path())
	if registered[path] {
		return
	}

	// First register all imports/dependencies
	imports := fd.Imports()
	for i := 0; i < imports.Len(); i++ {
		imp := imports.Get(i)
		registerFileDescriptor(imp, registered)
	}

	// Then register this file
	if err := protoregistry.GlobalFiles.RegisterFile(fd); err == nil {
		registered[path] = true
	} else {
		// File might already be registered
		registered[path] = true
	}
}

// reflectionResolver implements protodesc.Resolver to resolve proto file imports
type reflectionResolver struct {
	stream *grpcreflect.ClientStream
}

func (r *reflectionResolver) FindFileByPath(path string) (protoreflect.FileDescriptor, error) {
	files, err := r.stream.FileByFilename(path)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("file not found: %s", path)
	}

	resolver := &reflectionResolver{stream: r.stream}
	return protodesc.NewFile(files[0], resolver)
}

func (r *reflectionResolver) FindDescriptorByName(name protoreflect.FullName) (protoreflect.Descriptor, error) {
	files, err := r.stream.FileContainingSymbol(name)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("symbol not found: %s", name)
	}

	resolver := &reflectionResolver{stream: r.stream}
	fileDesc, err := protodesc.NewFile(files[0], resolver)
	if err != nil {
		return nil, err
	}

	// Search through messages, enums, services
	for i := 0; i < fileDesc.Messages().Len(); i++ {
		msg := fileDesc.Messages().Get(i)
		if msg.FullName() == name {
			return msg, nil
		}
	}

	for i := 0; i < fileDesc.Enums().Len(); i++ {
		enum := fileDesc.Enums().Get(i)
		if enum.FullName() == name {
			return enum, nil
		}
	}

	for i := 0; i < fileDesc.Services().Len(); i++ {
		svc := fileDesc.Services().Get(i)
		if svc.FullName() == name {
			return svc, nil
		}
	}

	return nil, fmt.Errorf("descriptor not found: %s", name)
}
