package gateway

import (
	"sync"

	"connectrpc.com/grpcreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// filteredNamer implements grpcreflect.Namer
type filteredNamer struct {
	serviceNames []string
	mu           sync.RWMutex
}

// Names returns all service names
func (n *filteredNamer) Names() []string {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.serviceNames
}

// NewFilteredReflector creates a new reflector that uses a custom Namer
// to filter services exposed via reflection.
// It relies on the caller (Gateway) to filter the serviceNames list.
func NewFilteredReflector(
	serviceNames []string,
) *grpcreflect.Reflector {
	namer := &filteredNamer{
		serviceNames: serviceNames,
	}

	// We use the global registry for resolution, assuming that
	// filteredNamer.Names() only returns safe services.
	// We don't need a custom resolver anymore since we treat entire services as internal/external.
	return grpcreflect.NewReflector(
		namer,
		grpcreflect.WithDescriptorResolver(protoregistry.GlobalFiles),
	)
}
