package gateway

import (
	"fmt"
	"sync"

	"connectrpc.com/grpcreflect"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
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

// filteredDescriptorResolver wraps the default resolver and filters internal methods
type filteredDescriptorResolver struct {
	protodesc.Resolver
	internalMethods map[string]bool
}

// FindDescriptorByName filters out internal methods when resolving service descriptors
func (r *filteredDescriptorResolver) FindDescriptorByName(name protoreflect.FullName) (protoreflect.Descriptor, error) {
	desc, err := r.Resolver.FindDescriptorByName(name)
	if err != nil {
		return nil, err
	}

	// If this is a service descriptor, we need to filter its methods
	if svcDesc, ok := desc.(protoreflect.ServiceDescriptor); ok {
		return &filteredServiceDescriptor{
			ServiceDescriptor: svcDesc,
			internalMethods:   r.internalMethods,
		}, nil
	}

	return desc, nil
}

// filteredServiceDescriptor wraps a ServiceDescriptor and filters internal methods
type filteredServiceDescriptor struct {
	protoreflect.ServiceDescriptor
	internalMethods map[string]bool
}

func (f *filteredServiceDescriptor) Methods() protoreflect.MethodDescriptors {
	return &filteredMethodDescriptors{
		MethodDescriptors: f.ServiceDescriptor.Methods(),
		serviceName:       string(f.FullName()),
		internalMethods:   f.internalMethods,
	}
}

// filteredMethodDescriptors filters out internal methods
type filteredMethodDescriptors struct {
	protoreflect.MethodDescriptors
	serviceName     string
	internalMethods map[string]bool
}

func (f *filteredMethodDescriptors) Len() int {
	count := 0
	for i := 0; i < f.MethodDescriptors.Len(); i++ {
		method := f.MethodDescriptors.Get(i)
		methodPath := fmt.Sprintf("/%s/%s", f.serviceName, method.Name())
		if !f.internalMethods[methodPath] {
			count++
		}
	}
	return count
}

func (f *filteredMethodDescriptors) Get(i int) protoreflect.MethodDescriptor {
	// Build a list of non-internal methods
	var filteredMethods []protoreflect.MethodDescriptor
	for j := 0; j < f.MethodDescriptors.Len(); j++ {
		method := f.MethodDescriptors.Get(j)
		methodPath := fmt.Sprintf("/%s/%s", f.serviceName, method.Name())
		if !f.internalMethods[methodPath] {
			filteredMethods = append(filteredMethods, method)
		}
	}

	if i < 0 || i >= len(filteredMethods) {
		return nil
	}
	return filteredMethods[i]
}

func (f *filteredMethodDescriptors) ByName(name protoreflect.Name) protoreflect.MethodDescriptor {
	methodPath := fmt.Sprintf("/%s/%s", f.serviceName, name)
	if f.internalMethods[methodPath] {
		// Internal method - don't expose it
		return nil
	}
	return f.MethodDescriptors.ByName(name)
}

// NewFilteredReflector creates a new reflector that filters out internal methods
// It uses a custom Namer and DescriptorResolver to filter internal RPCs from reflection
func NewFilteredReflector(
	serviceNames []string,
	internalEndpoints map[string]bool,
) *grpcreflect.Reflector {
	namer := &filteredNamer{
		serviceNames: serviceNames,
	}

	// Create a filtered descriptor resolver that wraps the default registry
	resolver := &filteredDescriptorResolver{
		Resolver:        protoregistry.GlobalFiles,
		internalMethods: internalEndpoints,
	}

	// Create reflector with custom namer and resolver
	return grpcreflect.NewReflector(
		namer,
		grpcreflect.WithDescriptorResolver(resolver),
	)
}
