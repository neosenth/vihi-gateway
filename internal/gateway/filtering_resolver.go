package gateway

import (
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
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
// For public ServiceDescriptors, returns a descriptor from a filtered file (internal
// services stripped) so reflection clients that parse the file do not see internal services.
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

	// If the resolved descriptor is a service, return it from a filtered file so that
	// when the reflection handler sends the file to the client, internal services are not included.
	if svc, ok := desc.(protoreflect.ServiceDescriptor); ok {
		filtered, err := r.serviceDescriptorFromFilteredFile(svc)
		if err != nil {
			return nil, err
		}
		return filtered, nil
	}

	// If it is a method, ensure its parent service is not internal.
	if method, ok := desc.(protoreflect.MethodDescriptor); ok {
		parent := method.Parent()
		if parent != nil && isInternalService(string(parent.FullName())) {
			return nil, protoregistry.NotFound
		}
	}

	return desc, nil
}

// serviceDescriptorFromFilteredFile returns the same service descriptor but whose
// ParentFile() is a file with internal services and their request/response types removed.
func (r *filteringResolver) serviceDescriptorFromFilteredFile(svc protoreflect.ServiceDescriptor) (protoreflect.ServiceDescriptor, error) {
	origFile := svc.ParentFile()
	if origFile == nil {
		return svc, nil
	}
	fdProto := protodesc.ToFileDescriptorProto(origFile)
	fdClone := proto.Clone(fdProto).(*descriptorpb.FileDescriptorProto)

	// Collect type names used only by internal service methods (not by public methods).
	typesToRemove := collectInternalOnlyTypeNames(fdClone)

	// Remove internal services from the file.
	filteredServices := fdClone.Service[:0]
	for _, s := range fdClone.Service {
		if s == nil || s.Name == nil {
			continue
		}
		simpleName := s.GetName()
		if strings.HasPrefix(simpleName, "Internal") {
			continue
		}
		filteredServices = append(filteredServices, s)
	}
	fdClone.Service = filteredServices

	// Remove message types that are request/response of internal services only.
	if len(typesToRemove) > 0 {
		pkg := fdClone.GetPackage()
		fdClone.MessageType = filterMessageTypes(fdClone.MessageType, pkg, "", typesToRemove)
		// Remove top-level enum types that are only used by internal.
		fdClone.EnumType = filterEnumTypes(fdClone.EnumType, pkg, "", typesToRemove)
	}

	filteredFile, err := protodesc.NewFile(fdClone, r.underlying)
	if err != nil {
		// Fall back to original descriptor if we can't build filtered file (e.g. dependency issues).
		return svc, nil
	}
	// Return the service descriptor from the filtered file (same full name).
	targetName := svc.FullName()
	services := filteredFile.Services()
	for i := 0; i < services.Len(); i++ {
		s := services.Get(i)
		if s.FullName() == targetName {
			return s, nil
		}
	}
	// Should not happen if we kept our service in the filter.
	return svc, nil
}

// normalizeTypeName returns the fully-qualified type name without a leading dot.
func normalizeTypeName(name string) string {
	return strings.TrimPrefix(name, ".")
}

// collectInternalOnlyTypeNames returns the set of type names (messages/enums) that are
// used as input or output of internal service methods but not of public service methods.
func collectInternalOnlyTypeNames(fd *descriptorpb.FileDescriptorProto) map[string]bool {
	internalTypes := make(map[string]bool)
	publicTypes := make(map[string]bool)
	for _, s := range fd.Service {
		if s == nil {
			continue
		}
		isInternal := s.Name != nil && strings.HasPrefix(s.GetName(), "Internal")
		for _, m := range s.Method {
			if m == nil {
				continue
			}
			if in := m.GetInputType(); in != "" {
				n := normalizeTypeName(in)
				if isInternal {
					internalTypes[n] = true
				} else {
					publicTypes[n] = true
				}
			}
			if out := m.GetOutputType(); out != "" {
				n := normalizeTypeName(out)
				if isInternal {
					internalTypes[n] = true
				} else {
					publicTypes[n] = true
				}
			}
		}
	}
	// Remove any type that is also used by a public service.
	for t := range publicTypes {
		delete(internalTypes, t)
	}
	return internalTypes
}

// filterMessageTypes returns a slice of message descriptors excluding any whose full name
// is in typesToRemove (and recursively filters nested types).
func filterMessageTypes(msgs []*descriptorpb.DescriptorProto, pkg, prefix string, typesToRemove map[string]bool) []*descriptorpb.DescriptorProto {
	if len(typesToRemove) == 0 {
		return msgs
	}
	var out []*descriptorpb.DescriptorProto
	for _, m := range msgs {
		if m == nil {
			continue
		}
		fullName := fullMessageName(pkg, prefix, m.GetName())
		if typesToRemove[fullName] {
			continue
		}
		// Recursively filter nested types and enums.
		if len(m.NestedType) > 0 || len(m.EnumType) > 0 {
			m = proto.Clone(m).(*descriptorpb.DescriptorProto)
			m.NestedType = filterMessageTypes(m.NestedType, pkg, fullName+".", typesToRemove)
			m.EnumType = filterEnumTypes(m.EnumType, pkg, fullName+".", typesToRemove)
		}
		out = append(out, m)
	}
	return out
}

func fullMessageName(pkg, prefix, localName string) string {
	if prefix != "" {
		return prefix + localName
	}
	if pkg != "" {
		return pkg + "." + localName
	}
	return localName
}

// filterEnumTypes returns a slice of enum descriptors excluding any whose full name is in typesToRemove.
func filterEnumTypes(enums []*descriptorpb.EnumDescriptorProto, pkg, prefix string, typesToRemove map[string]bool) []*descriptorpb.EnumDescriptorProto {
	if len(typesToRemove) == 0 {
		return enums
	}
	var out []*descriptorpb.EnumDescriptorProto
	for _, e := range enums {
		if e == nil {
			continue
		}
		fullName := fullMessageName(pkg, prefix, e.GetName())
		if typesToRemove[fullName] {
			continue
		}
		out = append(out, e)
	}
	return out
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
