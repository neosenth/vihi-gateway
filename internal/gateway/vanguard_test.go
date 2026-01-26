package gateway

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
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
	_, err := NewGateway(nil, false)
	if err == nil {
		t.Fatal("NewGateway(nil) expected error, got nil")
	}
	_, err = NewGateway([]string{}, false)
	if err == nil {
		t.Fatal("NewGateway([]) expected error, got nil")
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
