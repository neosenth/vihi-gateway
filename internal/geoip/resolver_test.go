package geoip

import (
	"net"
	"path/filepath"
	"testing"
)

func TestParsePublicIPRejectsInvalidAndNonPublicAddresses(t *testing.T) {
	rejected := []string{
		"",
		"not-an-ip",
		"10.0.0.1",
		"127.0.0.1",
		"169.254.1.1",
		"224.0.0.1",
		"0.0.0.0",
		"100.64.0.1",
		"192.88.99.1",
		"192.0.2.10",
		"198.18.0.1",
		"198.51.100.10",
		"203.0.113.10",
		"::1",
		"fc00::1",
		"fe80::1",
		"64:ff9b::808:808",
		"100::1",
		"2001::1",
		"2001:db8::1",
		"2002::1",
	}
	for _, raw := range rejected {
		if ip, ok := ParsePublicIP(raw); ok || ip != nil {
			t.Fatalf("expected %q to be rejected, got %v", raw, ip)
		}
	}
}

func TestParsePublicIPAcceptsPublicAddresses(t *testing.T) {
	for _, raw := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		ip, ok := ParsePublicIP(raw)
		if !ok {
			t.Fatalf("expected %q to be accepted", raw)
		}
		if net.ParseIP(raw).String() != ip.String() {
			t.Fatalf("expected canonical %q, got %q", net.ParseIP(raw).String(), ip.String())
		}
	}
}

func TestLocationFromCityRecordUsesDBIPFields(t *testing.T) {
	lat := 12.9716
	lng := 77.5946
	record := cityRecord{}
	record.City.Names = map[string]string{"en": "Bengaluru"}
	record.Country.ISOCode = "IN"
	record.Country.Names = map[string]string{"en": "India"}
	record.Location.Latitude = &lat
	record.Location.Longitude = &lng

	location, ok := locationFromCityRecord(record)
	if !ok {
		t.Fatal("expected DB-IP city record to resolve")
	}
	if location.Latitude != lat || location.Longitude != lng {
		t.Fatalf("expected coordinates %v,%v, got %v,%v", lat, lng, location.Latitude, location.Longitude)
	}
	if location.City != "Bengaluru" || location.Country != "India" || location.CountryCode != "IN" {
		t.Fatalf("unexpected location metadata: %+v", location)
	}
	if location.PlaceName != "Bengaluru, India" {
		t.Fatalf("expected place name %q, got %q", "Bengaluru, India", location.PlaceName)
	}
}

func TestLocationFromCityRecordRejectsMissingOrInvalidCoordinates(t *testing.T) {
	validLat := 12.9716
	invalidLat := 91.0
	lng := 77.5946

	for name, record := range map[string]cityRecord{
		"missing_latitude": func() cityRecord {
			record := cityRecord{}
			record.Location.Longitude = &lng
			return record
		}(),
		"missing_longitude": func() cityRecord {
			record := cityRecord{}
			record.Location.Latitude = &validLat
			return record
		}(),
		"invalid_latitude": func() cityRecord {
			record := cityRecord{}
			record.Location.Latitude = &invalidLat
			record.Location.Longitude = &lng
			return record
		}(),
	} {
		if location, ok := locationFromCityRecord(record); ok || location != nil {
			t.Fatalf("%s: expected record to be rejected, got %+v", name, location)
		}
	}
}

func TestNewResolverRejectsEmptyOrMissingDatabase(t *testing.T) {
	for _, path := range []string{"", filepath.Join(t.TempDir(), "missing.mmdb")} {
		resolver, err := NewResolver(path, CacheConfig{Enabled: true})
		if err == nil {
			_ = resolver.Close()
			t.Fatalf("expected NewResolver(%q) to fail", path)
		}
	}
}
