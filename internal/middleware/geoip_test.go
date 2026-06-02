package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	gatewaygeoip "vihi-gateway/internal/geoip"
)

type fakeGeoIPResolver struct {
	location *gatewaygeoip.Location
	found    bool
	seenIP   string
}

func (f *fakeGeoIPResolver) Resolve(rawIP string) (*gatewaygeoip.Location, bool) {
	f.seenIP = rawIP
	if !f.found {
		return nil, false
	}
	return f.location, true
}

func TestGeoIPMiddlewareStripsSpoofedHeadersAndSetsTrustedHeaders(t *testing.T) {
	resolver := &fakeGeoIPResolver{
		found: true,
		location: &gatewaygeoip.Location{
			Latitude:    37.422,
			Longitude:   -122.085,
			City:        "Mountain View",
			Country:     "United States",
			CountryCode: "US",
		},
	}
	middleware := NewGeoIPMiddleware(resolver, true)

	req := httptest.NewRequest(http.MethodPost, "/user.v1.UserService/GetMe", nil)
	req.Header.Set(HeaderClientIP, "8.8.8.8")
	req.Header.Set(HeaderGeoCity, "Spoofed")
	req.Header.Set("X-Geo-Anything", "spoofed")
	req.Header["x-geo-lowercase"] = []string{"spoofed"}
	rr := httptest.NewRecorder()

	handler := middleware.Enrich(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get(HeaderGeoCity); got != "Mountain View" {
			t.Fatalf("expected trusted city header, got %q", got)
		}
		if got := r.Header.Get("X-Geo-Anything"); got != "" {
			t.Fatalf("expected arbitrary spoofed geo header to be stripped, got %q", got)
		}
		if got := r.Header["x-geo-lowercase"]; len(got) > 0 {
			t.Fatalf("expected lowercase spoofed geo header to be stripped, got %q", got)
		}
		if got := r.Header.Get(HeaderGeoSource); got != GeoSourceIPCoarse {
			t.Fatalf("expected geo source %q, got %q", GeoSourceIPCoarse, got)
		}
		if got := r.Header.Get(HeaderGeoLatitude); got != "37.422000" {
			t.Fatalf("expected formatted latitude, got %q", got)
		}
		w.WriteHeader(http.StatusOK)
	}))

	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	if resolver.seenIP != "8.8.8.8" {
		t.Fatalf("expected resolver to use canonical client IP, got %q", resolver.seenIP)
	}
}

func TestGeoIPMiddlewareOmitsHeadersWhenDisabledOrMissing(t *testing.T) {
	for name, middleware := range map[string]*GeoIPMiddleware{
		"disabled": NewGeoIPMiddleware(&fakeGeoIPResolver{
			found:    true,
			location: &gatewaygeoip.Location{Latitude: 1, Longitude: 1, City: "City"},
		}, false),
		"missing": NewGeoIPMiddleware(&fakeGeoIPResolver{found: false}, true),
		"nil":     NewGeoIPMiddleware(nil, true),
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/user.v1.UserService/GetMe", nil)
			req.Header.Set(HeaderClientIP, "8.8.8.8")
			req.Header.Set(HeaderGeoCity, "Spoofed")
			rr := httptest.NewRecorder()

			handler := middleware.Enrich(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get(HeaderGeoCity); got != "" {
					t.Fatalf("expected no geo city header, got %q", got)
				}
				w.WriteHeader(http.StatusOK)
			}))

			handler.ServeHTTP(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d", rr.Code)
			}
		})
	}
}
