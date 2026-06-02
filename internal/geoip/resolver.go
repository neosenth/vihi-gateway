package geoip

import (
	"errors"
	"math"
	"net"
	"strings"
	"time"

	"github.com/oschwald/maxminddb-golang"
)

type Location struct {
	Latitude    float64
	Longitude   float64
	City        string
	Country     string
	CountryCode string
	PlaceName   string
}

type CacheConfig struct {
	Enabled     bool
	MaxEntries  int
	TTL         time.Duration
	NegativeTTL time.Duration
}

type Resolver struct {
	reader      *maxminddb.Reader
	cache       *TTLCache
	cacheConfig CacheConfig
}

type cityRecord struct {
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Country struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"country"`
	RegisteredCountry struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"registered_country"`
	Location struct {
		Latitude  *float64 `maxminddb:"latitude"`
		Longitude *float64 `maxminddb:"longitude"`
	} `maxminddb:"location"`
}

var specialUseNetworks = mustParseSpecialUseNetworks([]string{
	"0.0.0.0/8",
	"100.64.0.0/10",
	"192.0.0.0/24",
	"192.88.99.0/24",
	"192.0.2.0/24",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"240.0.0.0/4",
	"64:ff9b::/96",
	"64:ff9b:1::/48",
	"100::/64",
	"2001::/23",
	"2001:db8::/32",
	"2002::/16",
})

func NewResolver(dbPath string, cacheConfig CacheConfig) (*Resolver, error) {
	dbPath = strings.TrimSpace(dbPath)
	if dbPath == "" {
		return nil, errors.New("geoip database path is empty")
	}
	reader, err := maxminddb.Open(dbPath)
	if err != nil {
		return nil, err
	}
	resolver := &Resolver{
		reader:      reader,
		cacheConfig: normalizeCacheConfig(cacheConfig),
	}
	if resolver.cacheConfig.Enabled {
		resolver.cache = NewTTLCache(resolver.cacheConfig.MaxEntries, time.Now)
	}
	return resolver, nil
}

func (r *Resolver) Close() error {
	if r == nil || r.reader == nil {
		return nil
	}
	return r.reader.Close()
}

func (r *Resolver) Resolve(rawIP string) (*Location, bool) {
	ip, ok := ParsePublicIP(rawIP)
	if !ok {
		return nil, false
	}
	key := ip.String()
	if r.cache != nil {
		if loc, found, cached := r.cache.Get(key); cached {
			return loc, found
		}
	}

	loc, found := r.resolvePublicIP(ip)
	if r.cache != nil {
		ttl := r.cacheConfig.NegativeTTL
		if found {
			ttl = r.cacheConfig.TTL
		}
		r.cache.Set(key, loc, found, ttl)
	}
	return loc, found
}

func (r *Resolver) resolvePublicIP(ip net.IP) (*Location, bool) {
	if r == nil || r.reader == nil || !IsPublicIP(ip) {
		return nil, false
	}
	var record cityRecord
	if err := r.reader.Lookup(ip, &record); err != nil {
		return nil, false
	}
	return locationFromCityRecord(record)
}

func locationFromCityRecord(record cityRecord) (*Location, bool) {
	if record.Location.Latitude == nil || record.Location.Longitude == nil {
		return nil, false
	}
	lat := *record.Location.Latitude
	lng := *record.Location.Longitude
	if !isValidLatitude(lat) || !isValidLongitude(lng) {
		return nil, false
	}

	city := strings.TrimSpace(record.City.Names["en"])
	country := strings.TrimSpace(record.Country.Names["en"])
	countryCode := strings.TrimSpace(record.Country.ISOCode)
	if country == "" {
		country = strings.TrimSpace(record.RegisteredCountry.Names["en"])
	}
	if countryCode == "" {
		countryCode = strings.TrimSpace(record.RegisteredCountry.ISOCode)
	}

	return &Location{
		Latitude:    lat,
		Longitude:   lng,
		City:        city,
		Country:     country,
		CountryCode: countryCode,
		PlaceName:   placeName(city, country),
	}, true
}

func ParsePublicIP(raw string) (net.IP, bool) {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if !IsPublicIP(ip) {
		return nil, false
	}
	return normalizeIP(ip), true
}

func IsPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip = normalizeIP(ip); ip == nil {
		return false
	}
	return !ip.IsPrivate() &&
		!ip.IsLoopback() &&
		!ip.IsLinkLocalUnicast() &&
		!ip.IsLinkLocalMulticast() &&
		!ip.IsMulticast() &&
		!ip.IsUnspecified() &&
		!isSpecialUseIP(ip)
}

func normalizeIP(ip net.IP) net.IP {
	if ip == nil {
		return nil
	}
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip.To16()
}

func isSpecialUseIP(ip net.IP) bool {
	for _, network := range specialUseNetworks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func mustParseSpecialUseNetworks(cidrs []string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(err)
		}
		out = append(out, network)
	}
	return out
}

func placeName(city, country string) string {
	switch {
	case city != "" && country != "":
		return city + ", " + country
	case city != "":
		return city
	default:
		return country
	}
}

func isValidLatitude(value float64) bool {
	return isFiniteCoordinate(value) && value >= -90 && value <= 90
}

func isValidLongitude(value float64) bool {
	return isFiniteCoordinate(value) && value >= -180 && value <= 180
}

func isFiniteCoordinate(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func normalizeCacheConfig(cfg CacheConfig) CacheConfig {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 50000
	}
	if cfg.TTL <= 0 {
		cfg.TTL = 24 * time.Hour
	}
	if cfg.NegativeTTL <= 0 {
		cfg.NegativeTTL = 5 * time.Minute
	}
	return cfg
}
