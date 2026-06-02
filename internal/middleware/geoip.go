package middleware

import (
	"net/http"
	"strconv"
	"strings"

	gatewaygeoip "vihi-gateway/internal/geoip"
)

const (
	HeaderGeoSource      = "X-Geo-Source"
	HeaderGeoCity        = "X-Geo-City"
	HeaderGeoCountry     = "X-Geo-Country"
	HeaderGeoCountryCode = "X-Geo-Country-Code"
	HeaderGeoLatitude    = "X-Geo-Latitude"
	HeaderGeoLongitude   = "X-Geo-Longitude"

	GeoSourceIPCoarse = "ip_coarse"
)

type geoIPResolver interface {
	Resolve(rawIP string) (*gatewaygeoip.Location, bool)
}

type GeoIPMiddleware struct {
	resolver geoIPResolver
	enabled  bool
}

func NewGeoIPMiddleware(resolver geoIPResolver, enabled bool) *GeoIPMiddleware {
	return &GeoIPMiddleware{resolver: resolver, enabled: enabled}
}

func (m *GeoIPMiddleware) Enrich(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		StripGeoHeaders(r.Header)
		if m.enabled && m.resolver != nil {
			if loc, ok := m.resolver.Resolve(r.Header.Get(HeaderClientIP)); ok {
				setGeoHeaders(r.Header, loc)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func StripGeoHeaders(header http.Header) {
	for key := range header {
		if isGeoHeaderName(key) {
			delete(header, key)
		}
	}
}

func isGeoHeaderName(name string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "x-geo-")
}

func setGeoHeaders(header http.Header, loc *gatewaygeoip.Location) {
	if loc == nil {
		return
	}
	header.Set(HeaderGeoSource, GeoSourceIPCoarse)
	header.Set(HeaderGeoLatitude, strconv.FormatFloat(loc.Latitude, 'f', 6, 64))
	header.Set(HeaderGeoLongitude, strconv.FormatFloat(loc.Longitude, 'f', 6, 64))
	setOptionalHeader(header, HeaderGeoCity, loc.City)
	setOptionalHeader(header, HeaderGeoCountry, loc.Country)
	setOptionalHeader(header, HeaderGeoCountryCode, loc.CountryCode)
}

func setOptionalHeader(header http.Header, name, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		header.Del(name)
		return
	}
	header.Set(name, value)
}
