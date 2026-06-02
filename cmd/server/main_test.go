package main

import (
	"path/filepath"
	"testing"

	"vihi-gateway/internal/config"
)

func TestOpenGeoIPResolverDisabledSkipsDatabase(t *testing.T) {
	resolver, err := openGeoIPResolver(config.GeoIPConfig{
		Enabled:       false,
		StrictStartup: true,
		DBPath:        filepath.Join(t.TempDir(), "missing.mmdb"),
	})
	if err != nil {
		t.Fatalf("expected disabled GeoIP to skip database open, got %v", err)
	}
	if resolver != nil {
		_ = resolver.Close()
		t.Fatal("expected nil resolver when GeoIP is disabled")
	}
}

func TestOpenGeoIPResolverStrictMissingDatabaseFails(t *testing.T) {
	resolver, err := openGeoIPResolver(config.GeoIPConfig{
		Enabled:       true,
		StrictStartup: true,
		DBPath:        filepath.Join(t.TempDir(), "missing.mmdb"),
	})
	if err == nil {
		if resolver != nil {
			_ = resolver.Close()
		}
		t.Fatal("expected strict GeoIP startup to fail when database is missing")
	}
}

func TestOpenGeoIPResolverNonStrictMissingDatabaseContinues(t *testing.T) {
	resolver, err := openGeoIPResolver(config.GeoIPConfig{
		Enabled:       true,
		StrictStartup: false,
		DBPath:        filepath.Join(t.TempDir(), "missing.mmdb"),
	})
	if err != nil {
		t.Fatalf("expected non-strict GeoIP startup to continue, got %v", err)
	}
	if resolver != nil {
		_ = resolver.Close()
		t.Fatal("expected nil resolver when database is missing in non-strict mode")
	}
}
