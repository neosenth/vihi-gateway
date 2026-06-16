package gateway

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"

	paymentv1connect "git.xsenth.com/neosenth/vihi-gen-go/payment/v1/paymentv1connect"
)

// TestStaticRoutes_PaymentServiceRegistered locks in that the celebrations-pivot
// payment.v1.PaymentService route is present in the generated catalog with the
// SERVICE_URL_PAYMENT-derived env key, and that the machine-only
// InternalPaymentService is NOT exposed via the gateway.
func TestStaticRoutes_PaymentServiceRegistered(t *testing.T) {
	routes := StaticServiceRoutes()

	var paymentEnvKey string
	foundPayment := false
	for _, route := range routes {
		if route.ServiceName == paymentv1connect.PaymentServiceName {
			foundPayment = true
			paymentEnvKey = route.EnvKey
		}
		if route.ServiceName == paymentv1connect.InternalPaymentServiceName {
			t.Fatalf("internal service %q must NOT be in the gateway static catalog", paymentv1connect.InternalPaymentServiceName)
		}
	}

	if !foundPayment {
		t.Fatalf("expected %q in StaticServiceRoutes(), routes=%v", paymentv1connect.PaymentServiceName, routes)
	}
	if paymentEnvKey != "PAYMENT" {
		t.Fatalf("expected payment EnvKey %q (=> SERVICE_URL_PAYMENT), got %q", "PAYMENT", paymentEnvKey)
	}
}

// TestRequiredServiceEnvKeys_IncludesPayment asserts the env-key surface the
// deploy must satisfy now includes PAYMENT (SERVICE_URL_PAYMENT) but never the
// internal service.
func TestRequiredServiceEnvKeys_IncludesPayment(t *testing.T) {
	keys := RequiredServiceEnvKeys()
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		seen[k] = true
	}
	if !seen["PAYMENT"] {
		t.Fatalf("expected PAYMENT in RequiredServiceEnvKeys(), got %v", keys)
	}
}

// TestNewGateway_PaymentRoutedWhenConfigured proves the EnvKey=PAYMENT convention
// wires SERVICE_URL_PAYMENT to the public payment service, and that
// InternalPaymentService is never routed off the public backend.
func TestNewGateway_PaymentRoutedWhenConfigured(t *testing.T) {
	const backend = "http://payment-service:8011"
	g, err := NewGateway(map[string]string{
		"PAYMENT": backend,
	}, false, nil)
	if err != nil {
		t.Fatalf("NewGateway(payment) unexpected error: %v", err)
	}

	got, ok := g.serviceToURL[paymentv1connect.PaymentServiceName]
	if !ok {
		t.Fatalf("expected %q to be routed when SERVICE_URL_PAYMENT is set", paymentv1connect.PaymentServiceName)
	}
	if got != backend {
		t.Fatalf("expected payment route backend %q, got %q", backend, got)
	}

	if _, ok := g.serviceToURL[paymentv1connect.InternalPaymentServiceName]; ok {
		t.Fatalf("internal payment service must never be routed without an explicit allowlist")
	}
}

// TestNewGateway_PaymentSkippedWhenUnconfigured proves payment is optional: with
// no SERVICE_URL_PAYMENT the route is simply skipped (no startup failure) and the
// endpoint 404s, matching the partial-routing behavior of every other service.
func TestNewGateway_PaymentSkippedWhenUnconfigured(t *testing.T) {
	g, err := NewGateway(map[string]string{
		"USER": "http://user-service:8001",
	}, false, nil)
	if err != nil {
		t.Fatalf("NewGateway(no payment) unexpected error: %v", err)
	}
	if _, ok := g.serviceToURL[paymentv1connect.PaymentServiceName]; ok {
		t.Fatalf("did not expect %q to be routed without SERVICE_URL_PAYMENT", paymentv1connect.PaymentServiceName)
	}

	handler := g.Handler()
	req := httptest.NewRequest(http.MethodPost, "/payment.v1.PaymentService/GetPaymentStatus", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unconfigured payment service, got %d", rr.Code)
	}
}

// TestHandler_InternalPaymentEndpointRejected proves the gateway rejects the
// machine-only payment endpoint by path (Internal* prefix), even if a backend
// were misconfigured into the route table.
func TestHandler_InternalPaymentEndpointRejected(t *testing.T) {
	g := &Gateway{
		serviceToURL: map[string]string{
			paymentv1connect.PaymentServiceName: "http://backend",
		},
		proxies:      map[string]*httputil.ReverseProxy{"http://backend": httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "backend"})},
		serviceNames: []string{paymentv1connect.PaymentServiceName},
	}
	handler := g.Handler()

	req := httptest.NewRequest(http.MethodPost, "/payment.v1.InternalPaymentService/CreateAdvanceIntent", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected internal payment endpoint to be rejected with 404, got %d", rr.Code)
	}
	if body := rr.Body.String(); body != "endpoint not available\n" {
		t.Fatalf("body = %q", body)
	}
}
