package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"

	feedv1connect "git.xsenth.com/neosenth/vihi-gen-go/feed/v1/feedv1connect"
	userv1connect "git.xsenth.com/neosenth/vihi-gen-go/user/v1/userv1connect"
)

func TestExtractServiceName(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		expected string
	}{
		{"empty", "", ""},
		{"slash only", "/", ""},
		{"normal connect path", "/user.v1.UserService/GetUser", "user.v1.UserService"},
		{"leading slash trimmed", "user.v1.UserService/GetUser", "user.v1.UserService"},
		{"method with slashes", "/pkg.Svc/Method/Sub", "pkg.Svc"},
		{"single segment", "/OnlyService", "OnlyService"},
		{"trailing slash", "/user.v1.UserService/", "user.v1.UserService"},
		{"multiple path segments", "/user.v1.UserService/Method/extra", "user.v1.UserService"},
		{"dot in package", "/video.v1.VideoService/Upload", "video.v1.VideoService"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractServiceName(tt.path)
			if got != tt.expected {
				t.Errorf("extractServiceName(%q) = %q, want %q", tt.path, got, tt.expected)
			}
		})
	}
}

func TestIsInternalService(t *testing.T) {
	tests := []struct {
		name     string
		fullName string
		want     bool
	}{
		{"internal video", "video.v1.InternalVideoService", true},
		{"internal media", "media.v1.InternalMediaService", true},
		{"public user", "user.v1.UserService", false},
		{"public video", "video.v1.VideoService", false},
		{"empty", "", false},
		{"single word internal", "InternalFoo", true},
		{"single word public", "UserService", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isInternalService(tt.fullName)
			if got != tt.want {
				t.Errorf("isInternalService(%q) = %v, want %v", tt.fullName, got, tt.want)
			}
		})
	}
}

func TestNewGateway_EmptyURLs(t *testing.T) {
	g, err := NewGateway(nil, false, nil)
	if err != nil {
		t.Fatalf("NewGateway(nil) unexpected error: %v", err)
	}
	if got := len(g.ServiceNames()); got != 0 {
		t.Fatalf("NewGateway(nil) expected 0 services, got %d", got)
	}
	g, err = NewGateway(map[string]string{}, false, nil)
	if err != nil {
		t.Fatalf("NewGateway(empty map) unexpected error: %v", err)
	}
	if got := len(g.ServiceNames()); got != 0 {
		t.Fatalf("NewGateway(empty map) expected 0 services, got %d", got)
	}
}

func TestNewGateway_PartialRoutingConfiguredOnly(t *testing.T) {
	g, err := NewGateway(map[string]string{
		"USER": "http://user-service:8001",
	}, false, nil)
	if err != nil {
		t.Fatalf("NewGateway(partial) unexpected error: %v", err)
	}

	names := g.ServiceNames()
	if len(names) != 1 || names[0] != userv1connect.UserServiceName {
		t.Fatalf("expected only %s in routed services, got %v", userv1connect.UserServiceName, names)
	}

	// Unconfigured service should not be routable.
	handler := g.Handler()
	req := httptest.NewRequest(http.MethodPost, "/feed.v1.FeedService/GetForYouFeed", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unconfigured feed service, got %d", rr.Code)
	}
}

func TestNewGateway_FeedMLRouteOnlyWhenConfigured(t *testing.T) {
	g, err := NewGateway(map[string]string{
		"FEED": "http://feed-service:8007",
	}, false, nil)
	if err != nil {
		t.Fatalf("NewGateway(feed only) unexpected error: %v", err)
	}
	if _, ok := g.serviceToURL[feedv1connect.FeedMLServiceName]; ok {
		t.Fatalf("did not expect %s to be routed without FEED_ML", feedv1connect.FeedMLServiceName)
	}

	g, err = NewGateway(map[string]string{
		"FEED":    "http://feed-service:8007",
		"FEED_ML": "http://feed-ml:50051",
	}, false, nil)
	if err != nil {
		t.Fatalf("NewGateway(feed+feedml) unexpected error: %v", err)
	}
	if got, ok := g.serviceToURL[feedv1connect.FeedMLServiceName]; !ok || got != "http://feed-ml:50051" {
		t.Fatalf("expected %s route to feed-ml, got %q (exists=%v)", feedv1connect.FeedMLServiceName, got, ok)
	}
}

func TestHandler_InvalidPath(t *testing.T) {
	g := &Gateway{
		serviceToURL: map[string]string{"user.v1.UserService": "http://backend"},
		proxies:      map[string]*httputil.ReverseProxy{"http://backend": httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "backend"})},
		serviceNames: []string{"user.v1.UserService"},
	}
	handler := g.Handler()

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Errorf("path \"/\" expected 400, got %d", rr.Code)
	}
}

func TestHandler_ServiceNotFound(t *testing.T) {
	g := &Gateway{
		serviceToURL: map[string]string{"user.v1.UserService": "http://backend"},
		proxies:      map[string]*httputil.ReverseProxy{"http://backend": httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "backend"})},
		serviceNames: []string{"user.v1.UserService"},
	}
	handler := g.Handler()

	req := httptest.NewRequest(http.MethodPost, "/unknown.v1.UnknownService/Do", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Errorf("unknown service expected 404, got %d", rr.Code)
	}
	if body := rr.Body.String(); body != "service not found: unknown.v1.UnknownService\n" {
		t.Errorf("body = %q", body)
	}
}

func TestHandler_InternalEndpoint(t *testing.T) {
	// Internal services are never in serviceToURL in production; isInternalEndpoint rejects by path first.
	g := &Gateway{
		serviceToURL: map[string]string{},
		proxies:      map[string]*httputil.ReverseProxy{},
		serviceNames: []string{},
	}
	handler := g.Handler()

	req := httptest.NewRequest(http.MethodPost, "/video.v1.InternalVideoService/Do", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Errorf("internal endpoint expected 404, got %d", rr.Code)
	}
	if body := rr.Body.String(); body != "endpoint not available\n" {
		t.Errorf("body = %q", body)
	}
}

func TestHandler_AllowlistedInternalEndpointRoutes(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/video.v1.InternalVideoService/UpdateVideoStatus" {
			t.Errorf("backend received path %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer backend.Close()

	u, _ := url.Parse(backend.URL)
	proxy := httputil.NewSingleHostReverseProxy(u)

	g := &Gateway{
		serviceToURL: map[string]string{"video.v1.InternalVideoService": backend.URL},
		proxies:      map[string]*httputil.ReverseProxy{backend.URL: proxy},
		serviceNames: []string{"video.v1.InternalVideoService"},
		allowedInternalEndpoints: map[string]bool{
			"/video.v1.InternalVideoService/UpdateVideoStatus": true,
		},
	}
	handler := g.Handler()

	req := httptest.NewRequest(http.MethodPost, "/video.v1.InternalVideoService/UpdateVideoStatus", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Errorf("allowlisted internal endpoint expected 200, got %d", rr.Code)
	}
}

func TestNewGateway_InternalAllowlistMapsToPublicBackend(t *testing.T) {
	g, err := NewGateway(
		map[string]string{
			"VIDEO": "http://video-service:8002",
		},
		false,
		map[string]bool{
			"/video.v1.InternalVideoService/UpdateVideoStatus": true,
		},
	)
	if err != nil {
		t.Fatalf("NewGateway failed: %v", err)
	}

	got, ok := g.serviceToURL["video.v1.InternalVideoService"]
	if !ok {
		t.Fatalf("expected internal video service route to be mapped")
	}
	if got != "http://video-service:8002" {
		t.Fatalf("expected internal route backend to match video service, got %q", got)
	}
}

func TestHandler_ProxiesToBackend(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user.v1.UserService/GetUser" {
			t.Errorf("backend received path %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("backend-ok"))
	}))
	defer backend.Close()

	u, _ := url.Parse(backend.URL)
	proxy := httputil.NewSingleHostReverseProxy(u)

	g := &Gateway{
		serviceToURL: map[string]string{"user.v1.UserService": backend.URL},
		proxies:      map[string]*httputil.ReverseProxy{backend.URL: proxy},
		serviceNames: []string{"user.v1.UserService"},
	}
	handler := g.Handler()

	req := httptest.NewRequest(http.MethodPost, "/user.v1.UserService/GetUser", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Errorf("proxied request expected 200, got %d", rr.Code)
	}
	if body := rr.Body.String(); body != "backend-ok" {
		t.Errorf("body = %q", body)
	}
}

func TestHandler_RealtimeStreamsAssignAndForwardStreamSessionID(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		serviceName string
	}{
		{
			name:        "chat",
			path:        "/chat.v1.ChatService/MessageStream",
			serviceName: "chat.v1.ChatService",
		},
		{
			name:        "presence",
			path:        "/user.v1.UserService/PresenceStream",
			serviceName: "user.v1.UserService",
		},
		{
			name:        "notifications",
			path:        "/notification.v1.NotificationService/NotificationStream",
			serviceName: "notification.v1.NotificationService",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tt.path {
					t.Fatalf("backend received path %s", r.URL.Path)
				}
				streamID := r.Header.Get(streamSessionHeader)
				if streamID == "" {
					t.Fatalf("expected stream session header to be forwarded")
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(streamID))
			}))
			defer backend.Close()

			u, _ := url.Parse(backend.URL)
			proxy := httputil.NewSingleHostReverseProxy(u)
			g := &Gateway{
				serviceToURL: map[string]string{tt.serviceName: backend.URL},
				proxies:      map[string]*httputil.ReverseProxy{backend.URL: proxy},
				serviceNames: []string{tt.serviceName},
			}

			req := httptest.NewRequest(http.MethodPost, tt.path, nil)
			req = req.WithContext(context.WithValue(req.Context(), "user_id", "user-123"))
			rr := httptest.NewRecorder()

			g.Handler().ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d", rr.Code)
			}
			if req.Header.Get(streamSessionHeader) == "" {
				t.Fatalf("expected gateway to stamp stream session on inbound request")
			}
			if got := rr.Body.String(); got != req.Header.Get(streamSessionHeader) {
				t.Fatalf("expected backend to echo forwarded stream session, got %q want %q", got, req.Header.Get(streamSessionHeader))
			}
		})
	}
}

func TestCreateReverseProxy_StreamErrorHandlerSuppressesExpectedDisconnects(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{name: "chat", path: "/chat.v1.ChatService/MessageStream"},
		{name: "presence", path: "/user.v1.UserService/PresenceStream"},
		{name: "notifications", path: "/notification.v1.NotificationService/NotificationStream"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proxy, err := createReverseProxy("http://chat-service:8004", http.DefaultTransport)
			if err != nil {
				t.Fatalf("createReverseProxy returned error: %v", err)
			}

			req := httptest.NewRequest(http.MethodPost, tt.path, nil)
			req.Header.Set(streamSessionHeader, "stream-123")
			rr := httptest.NewRecorder()
			tracked := newStreamTrackingResponseWriter(rr)

			proxy.ErrorHandler(tracked, req, context.Canceled)

			if rr.Code != http.StatusOK {
				t.Fatalf("expected expected disconnect to avoid 502, got %d", rr.Code)
			}
			if body := rr.Body.String(); body != "" {
				t.Fatalf("expected empty body for expected disconnect, got %q", body)
			}
			if !errors.Is(tracked.ProxyError(), context.Canceled) {
				t.Fatalf("expected proxy error to be recorded")
			}
		})
	}
}

func TestCreateReverseProxy_StreamErrorHandlerReturnsBadGatewayForUnexpectedErrors(t *testing.T) {
	proxy, err := createReverseProxy("http://chat-service:8004", http.DefaultTransport)
	if err != nil {
		t.Fatalf("createReverseProxy returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/chat.v1.ChatService/MessageStream", nil)
	req.Header.Set(streamSessionHeader, "stream-123")
	rr := httptest.NewRecorder()
	tracked := newStreamTrackingResponseWriter(rr)

	proxy.ErrorHandler(tracked, req, errors.New("upstream exploded"))

	if rr.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for unexpected stream error, got %d", rr.Code)
	}
	if body := rr.Body.String(); body == "" {
		t.Fatalf("expected body for unexpected stream error")
	}
}

func TestCreateReverseProxy_RemovesInternalGeoResponseHeaders(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Service-Name", "backend")
		w.Header().Set("X-Geo-City", "Mountain View")
		w.Header().Set("X-Geo-Source", "ip_coarse")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer backend.Close()

	proxy, err := createReverseProxy(backend.URL, http.DefaultTransport)
	if err != nil {
		t.Fatalf("createReverseProxy returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/user.v1.UserService/GetMe", nil)
	rr := httptest.NewRecorder()
	proxy.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	for _, header := range []string{"X-Service-Name", "X-Geo-City", "X-Geo-Source"} {
		if got := rr.Header().Get(header); got != "" {
			t.Fatalf("expected %s response header to be stripped, got %q", header, got)
		}
	}
}

func TestHandler_BackendNotConfigured(t *testing.T) {
	// serviceToURL points to a URL that has no proxy in proxies (simulates misconfiguration)
	g := &Gateway{
		serviceToURL: map[string]string{"user.v1.UserService": "http://missing-backend"},
		proxies:      map[string]*httputil.ReverseProxy{}, // empty
		serviceNames: []string{"user.v1.UserService"},
	}
	handler := g.Handler()

	req := httptest.NewRequest(http.MethodPost, "/user.v1.UserService/GetUser", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Errorf("missing proxy expected 500, got %d", rr.Code)
	}
}

func TestServiceNames(t *testing.T) {
	names := []string{"user.v1.UserService", "video.v1.VideoService"}
	g := &Gateway{serviceNames: names}
	got := g.ServiceNames()
	if len(got) != 2 || got[0] != names[0] || got[1] != names[1] {
		t.Errorf("ServiceNames() = %v", got)
	}
}

func TestHandler_NilMaps(t *testing.T) {
	// Historically serviceToURL/proxies were nil; handler must not panic and should return 404 for "service not found"
	g := &Gateway{
		serviceToURL: nil,
		proxies:      nil,
		serviceNames: []string{"user.v1.UserService"},
	}
	handler := g.Handler()

	req := httptest.NewRequest(http.MethodPost, "/user.v1.UserService/GetUser", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Errorf("nil maps expected 404, got %d", rr.Code)
	}
}
