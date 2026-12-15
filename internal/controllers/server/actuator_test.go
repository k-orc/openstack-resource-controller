package server

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"k8s.io/utils/ptr"
)

func TestNeedsUpdate(t *testing.T) {
	testCases := []struct {
		name         string
		updateOpts   servers.UpdateOptsBuilder
		expectChange bool
	}{
		{
			name:         "Empty base opts",
			updateOpts:   servers.UpdateOpts{},
			expectChange: false,
		},
		{
			name:         "Updated opts",
			updateOpts:   servers.UpdateOpts{Name: "updated"},
			expectChange: true,
		},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := needsUpdate(tt.updateOpts)
			if got != tt.expectChange {
				t.Errorf("Expected change: %v, got: %v", tt.expectChange, got)
			}
		})
	}
}

func TestHandleNameUpdate(t *testing.T) {
	ptrToName := ptr.To[orcv1alpha1.OpenStackName]
	testCases := []struct {
		name          string
		newValue      *orcv1alpha1.OpenStackName
		existingValue string
		expectChange  bool
	}{
		{name: "Identical", newValue: ptrToName("name"), existingValue: "name", expectChange: false},
		{name: "Different", newValue: ptrToName("new-name"), existingValue: "name", expectChange: true},
		{name: "No value provided, existing is identical to object name", newValue: nil, existingValue: "object-name", expectChange: false},
		{name: "No value provided, existing is different from object name", newValue: nil, existingValue: "different-from-object-name", expectChange: true},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			resource := &orcv1alpha1.Server{}
			resource.Name = "object-name"
			resource.Spec = orcv1alpha1.ServerSpec{
				Resource: &orcv1alpha1.ServerResourceSpec{Name: tt.newValue},
			}
			osResource := &osResourceT{
				Server: servers.Server{Name: tt.existingValue},
			}

			updateOpts := servers.UpdateOpts{}
			handleNameUpdate(&updateOpts, resource, osResource)

			got, _ := needsUpdate(updateOpts)
			if got != tt.expectChange {
				t.Errorf("Expected change: %v, got: %v", tt.expectChange, got)
			}
		})

	}
}

func TestEffectiveServerGroupRef(t *testing.T) {
	ref := ptr.To[orcv1alpha1.KubernetesNameRef]
	testCases := []struct {
		name     string
		resource *orcv1alpha1.ServerResourceSpec
		expected *orcv1alpha1.KubernetesNameRef
	}{
		{name: "Nil resource", resource: nil, expected: nil},
		{name: "No server group", resource: &orcv1alpha1.ServerResourceSpec{}, expected: nil},
		{
			name:     "Scheduler hints without server group",
			resource: &orcv1alpha1.ServerResourceSpec{SchedulerHints: &orcv1alpha1.ServerSchedulerHints{}},
			expected: nil,
		},
		{
			name: "Deprecated top-level reference",
			//nolint:staticcheck // Exercise compatibility with ORC v2 manifests.
			resource: &orcv1alpha1.ServerResourceSpec{ServerGroupRef: ref("legacy")},
			expected: ref("legacy"),
		},
		{
			name: "Scheduler hints reference",
			resource: &orcv1alpha1.ServerResourceSpec{
				SchedulerHints: &orcv1alpha1.ServerSchedulerHints{ServerGroupRef: ref("nested")},
			},
			expected: ref("nested"),
		},
		{
			name: "Deprecated reference with unrelated scheduler hints",
			resource: &orcv1alpha1.ServerResourceSpec{
				//nolint:staticcheck // Exercise compatibility with ORC v2 manifests.
				ServerGroupRef: ref("legacy"),
				SchedulerHints: &orcv1alpha1.ServerSchedulerHints{
					DifferentHostServerRefs: []orcv1alpha1.KubernetesNameRef{"other"},
				},
			},
			expected: ref("legacy"),
		},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			got := effectiveServerGroupRef(tt.resource)
			if ptr.Deref(got, "") != ptr.Deref(tt.expected, "") || (got == nil) != (tt.expected == nil) {
				t.Errorf("Expected %v, got %v", ptr.Deref(tt.expected, "<nil>"), ptr.Deref(got, "<nil>"))
			}
		})
	}
}
