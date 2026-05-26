package gateway

import "sort"

// ServiceRoute maps a public service name to the backend URL key expected in env.
// Example: EnvKey "USER" -> env variable "SERVICE_URL_USER".
type ServiceRoute struct {
	ServiceName string
	EnvKey      string
}

// StaticServiceRoutes is generated from vihi-gen-go connect packages.
//go:generate sh -c "cd ../.. && go run ./tools/registrygen"

// RequiredServiceEnvKeys returns sorted env suffixes used by static routing.
func RequiredServiceEnvKeys() []string {
	routes := StaticServiceRoutes()
	seen := make(map[string]bool, len(routes))
	out := make([]string, 0, len(routes))
	for _, route := range routes {
		if seen[route.EnvKey] {
			continue
		}
		seen[route.EnvKey] = true
		out = append(out, route.EnvKey)
	}
	sort.Strings(out)
	return out
}
