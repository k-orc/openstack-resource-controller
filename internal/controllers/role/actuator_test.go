/*
Copyright The ORC Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package role

import (
	"context"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"go.uber.org/mock/gomock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/osclients/mock"
)

func TestNeedsUpdate(t *testing.T) {
	testCases := []struct {
		name         string
		updateOpts   roles.UpdateOpts
		expectChange bool
	}{
		{
			name:         "Empty base opts",
			updateOpts:   roles.UpdateOpts{},
			expectChange: false,
		},
		{
			name:         "Updated opts",
			updateOpts:   roles.UpdateOpts{Name: "updated"},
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
	ptrToName := ptr.To[orcv1alpha1.KeystoneName]
	testCases := []struct {
		name          string
		newValue      *orcv1alpha1.KeystoneName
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
			resource := &orcv1alpha1.Role{}
			resource.Name = "object-name"
			resource.Spec = orcv1alpha1.RoleSpec{
				Resource: &orcv1alpha1.RoleResourceSpec{Name: tt.newValue},
			}
			osResource := &osResourceT{Name: tt.existingValue}

			updateOpts := roles.UpdateOpts{}
			handleNameUpdate(&updateOpts, resource, osResource)

			got, _ := needsUpdate(updateOpts)
			if got != tt.expectChange {
				t.Errorf("Expected change: %v, got: %v", tt.expectChange, got)
			}
		})

	}
}

func TestHandleDescriptionUpdate(t *testing.T) {
	ptrToDescription := ptr.To[string]
	testCases := []struct {
		name          string
		newValue      *string
		existingValue string
		expectChange  bool
	}{
		{name: "Identical", newValue: ptrToDescription("desc"), existingValue: "desc", expectChange: false},
		{name: "Different", newValue: ptrToDescription("new-desc"), existingValue: "desc", expectChange: true},
		{name: "No value provided, existing is set", newValue: nil, existingValue: "desc", expectChange: true},
		{name: "No value provided, existing is empty", newValue: nil, existingValue: "", expectChange: false},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			resource := &orcv1alpha1.RoleResourceSpec{Description: tt.newValue}
			osResource := &osResourceT{Description: tt.existingValue}

			updateOpts := roles.UpdateOpts{}
			handleDescriptionUpdate(&updateOpts, resource, osResource)

			got, _ := needsUpdate(updateOpts)
			if got != tt.expectChange {
				t.Errorf("Expected change: %v, got: %v", tt.expectChange, got)
			}
		})

	}
}

func TestListOSResourcesForAdoption(t *testing.T) {
	const namespace = "test-namespace"

	testcases := []struct {
		name       string
		domainRef  *orcv1alpha1.KubernetesNameRef
		k8sObjects []client.Object
		wantAdopt  bool
	}{
		{
			name:      "Domain dosen't exist",
			domainRef: ptr.To[orcv1alpha1.KubernetesNameRef]("frankfurt"),
			wantAdopt: false,
		},
		{
			name:      "Domain exist but is not ready",
			domainRef: ptr.To[orcv1alpha1.KubernetesNameRef]("frankfurt"),
			k8sObjects: []client.Object{
				&orcv1alpha1.Domain{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "frankfurt",
						Namespace: namespace,
					},

					// No status here, which means the domain is considered as not ready
				},
			},
			wantAdopt: false,
		},

		{
			name:      "Domain exist and is ready",
			domainRef: ptr.To[orcv1alpha1.KubernetesNameRef]("frankfurt"),
			k8sObjects: []client.Object{
				&orcv1alpha1.Domain{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "frankfurt",
						Namespace: namespace,
					},
					Status: orcv1alpha1.DomainStatus{
						ID: ptr.To("abc123"),
						Conditions: []metav1.Condition{
							{Type: orcv1alpha1.ConditionAvailable, Status: metav1.ConditionTrue},
						},
					},
				},
			},
			wantAdopt: true,
		},
	}

	for _, tt := range testcases {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			if err := orcv1alpha1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			k8sclient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tt.k8sObjects...).Build()
			keystone := mock.NewMockRoleClient(gomock.NewController(t))

			if tt.wantAdopt {
				keystone.EXPECT().ListRoles(gomock.Any(), roles.ListOpts{Name: "operator", DomainID: "abc123"})
			}

			role := &orcv1alpha1.Role{
				ObjectMeta: metav1.ObjectMeta{Name: "operator", Namespace: namespace},
				Spec: orcv1alpha1.RoleSpec{
					Resource: &orcv1alpha1.RoleResourceSpec{DomainRef: tt.domainRef},
				},
			}
			actuator := roleActuator{osClient: keystone, k8sClient: k8sclient}
			_, canAdopt := actuator.ListOSResourcesForAdoption(context.Background(), role)

			if canAdopt != tt.wantAdopt {
				t.Errorf("canAdopt: want %v, got %v", tt.wantAdopt, canAdopt)
			}
		})
	}
}
