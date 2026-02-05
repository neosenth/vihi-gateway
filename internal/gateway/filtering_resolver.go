package gateway

import (
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// filteringResolver wraps a protodesc.Resolver and prevents resolution of
// internal services (and symbols under them) so they are not exposed via
// gateway reflection.
type filteringResolver struct {
	underlying protodesc.Resolver
}

// NewFilteringResolver returns a resolver that delegates to underlying but
// returns protoregistry.NotFound for internal service names and for methods
// (or other symbols) under internal services.
func NewFilteringResolver(underlying protodesc.Resolver) protodesc.Resolver {
	return &filteringResolver{underlying: underlying}
}

// FindDescriptorByName implements protodesc.Resolver.
// Returns NotFound for internal services and for methods under internal services.
func (r *filteringResolver) FindDescriptorByName(name protoreflect.FullName) (protoreflect.Descriptor, error) {
	nameStr := string(name)

	// Block internal service names directly (e.g. "feed.v1.InternalFeedService").
	if isInternalService(nameStr) {
		return nil, protoregistry.NotFound
	}

	desc, err := r.underlying.FindDescriptorByName(name)
	if err != nil {
		return nil, err
	}

	// If the resolved descriptor is a service, we already allowed it (non-internal).
	// If it is a method, ensure its parent service is not internal.
	if method, ok := desc.(protoreflect.MethodDescriptor); ok {
		parent := method.Parent()
		if parent != nil && isInternalService(string(parent.FullName())) {
			return nil, protoregistry.NotFound
		}
	}

	return desc, nil
}

// FindFileByPath implements protodesc.Resolver.
// Returns NotFound for files that only contain internal services (no public ones).
func (r *filteringResolver) FindFileByPath(path string) (protoreflect.FileDescriptor, error) {
	fd, err := r.underlying.FindFileByPath(path)
	if err != nil {
		return nil, err
	}

	// If the file contains at least one public service, allow it (for dependency resolution).
	services := fd.Services()
	for i := 0; i < services.Len(); i++ {
		svc := services.Get(i)
		if !isInternalService(string(svc.FullName())) {
			return fd, nil
		}
	}

	// File only contains internal services (or no services) — hide it so "file by path"
	// does not expose internal-only files.
	if services.Len() > 0 {
		return nil, protoregistry.NotFound
	}

	// No services in file (e.g. only messages) — allow for dependency resolution.
	return fd, nil
}
