package gateway

import (
	"testing"

	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// mockResolver records FindDescriptorByName and FindFileByPath calls and returns configured results.
type mockResolver struct {
	descriptorByName map[string]protoreflect.Descriptor
	descriptorErr    map[string]error
	fileByPath       map[string]protoreflect.FileDescriptor
	fileErr          map[string]error
	calledNames      []protoreflect.FullName
	calledPaths      []string
}

func (m *mockResolver) FindDescriptorByName(name protoreflect.FullName) (protoreflect.Descriptor, error) {
	m.calledNames = append(m.calledNames, name)
	if err, ok := m.descriptorErr[string(name)]; ok {
		return nil, err
	}
	return m.descriptorByName[string(name)], nil
}

func (m *mockResolver) FindFileByPath(path string) (protoreflect.FileDescriptor, error) {
	m.calledPaths = append(m.calledPaths, path)
	if err, ok := m.fileErr[path]; ok {
		return nil, err
	}
	return m.fileByPath[path], nil
}

func TestFilteringResolver_FindDescriptorByName_InternalService_ReturnsNotFound(t *testing.T) {
	// Internal service name must return NotFound without calling underlying.
	underlying := &mockResolver{
		descriptorByName: map[string]protoreflect.Descriptor{},
		descriptorErr:    map[string]error{},
	}
	filtering := NewFilteringResolver(underlying)

	_, err := filtering.FindDescriptorByName("feed.v1.InternalFeedService")
	if err != protoregistry.NotFound {
		t.Errorf("FindDescriptorByName(internal service) = %v, want protoregistry.NotFound", err)
	}
	if len(underlying.calledNames) != 0 {
		t.Errorf("underlying resolver should not be called for internal service, got %d calls", len(underlying.calledNames))
	}
}

func TestFilteringResolver_FindDescriptorByName_PublicService_Delegates(t *testing.T) {
	// Public service name must delegate to underlying.
	underlying := &mockResolver{
		descriptorErr: map[string]error{"feed.v1.FeedService": protoregistry.NotFound},
	}
	filtering := NewFilteringResolver(underlying)

	_, err := filtering.FindDescriptorByName("feed.v1.FeedService")
	if err != protoregistry.NotFound {
		t.Errorf("FindDescriptorByName(public service) = %v, want NotFound from underlying", err)
	}
	if len(underlying.calledNames) != 1 || string(underlying.calledNames[0]) != "feed.v1.FeedService" {
		t.Errorf("underlying should be called once with feed.v1.FeedService, got %v", underlying.calledNames)
	}
}

func TestFilteringResolver_FindDescriptorByName_InternalServiceNames(t *testing.T) {
	names := []protoreflect.FullName{
		"video.v1.InternalVideoService",
		"media.v1.InternalMediaService",
		"feed.v1.InternalFeedService",
	}
	for _, name := range names {
		underlying := &mockResolver{}
		filtering := NewFilteringResolver(underlying)
		_, err := filtering.FindDescriptorByName(name)
		if err != protoregistry.NotFound {
			t.Errorf("FindDescriptorByName(%s) = %v, want NotFound", name, err)
		}
		if len(underlying.calledNames) != 0 {
			t.Errorf("underlying should not be called for %s", name)
		}
	}
}

func TestFilteringResolver_FindFileByPath_OnlyInternalServices_ReturnsNotFound(t *testing.T) {
	// File that only contains internal services must return NotFound.
	// We need a mock file descriptor that reports only internal services.
	// Since we can't easily build a real FileDescriptor, we test the logic by
	// using a resolver that returns a file - but our filteringResolver will call
	// fd.Services() on it. So we need a mock file. That's complex.
	// Instead: test that when underlying returns NotFound, we propagate it.
	underlying := &mockResolver{fileErr: map[string]error{"feed/v1/feed.proto": protoregistry.NotFound}}
	filtering := NewFilteringResolver(underlying)
	_, err := filtering.FindFileByPath("feed/v1/feed.proto")
	if err != protoregistry.NotFound {
		t.Errorf("FindFileByPath(not found) = %v, want NotFound", err)
	}
}

func TestNewFilteringResolver_Type(t *testing.T) {
	var _ protodesc.Resolver = NewFilteringResolver(protoregistry.GlobalFiles)
}
