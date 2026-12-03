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

package apivalidations

import (
	"context"
	"maps"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
)

func createManagedResource(ctx context.Context, kind, namespace, name string, resource map[string]any) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(orcv1alpha1.SchemeGroupVersion.WithKind(kind))
	obj.SetNamespace(namespace)
	obj.SetName(name)
	Expect(unstructured.SetNestedMap(obj.Object, resource, "spec", "resource")).To(Succeed())
	Expect(unstructured.SetNestedMap(obj.Object, map[string]any{
		"secretName": "openstack-credentials",
		"cloudName":  "openstack",
	}, "spec", "cloudCredentialsRef")).To(Succeed())
	Expect(k8sClient.Create(ctx, obj)).To(Succeed())
	return obj
}

var _ = Describe("Resource immutability", func() {
	var namespace *corev1.Namespace
	BeforeEach(func() {
		namespace = createNamespace()
	})

	DescribeTable("reject adding, removing, or changing an optional field",
		func(ctx context.Context, kind string, resource map[string]any, field string, initial, changed any) {
			obj := createManagedResource(ctx, kind, namespace.Name, "unset", resource)
			message := field + " is immutable"

			By("adding the field")
			addition := obj.DeepCopy()
			Expect(unstructured.SetNestedField(addition.Object, initial, "spec", "resource", field)).To(Succeed())
			Expect(k8sClient.Update(ctx, addition)).To(MatchError(ContainSubstring(message)))

			withField := maps.Clone(resource)
			withField[field] = initial
			obj = createManagedResource(ctx, kind, namespace.Name, "set", withField)

			By("removing the field")
			removal := obj.DeepCopy()
			unstructured.RemoveNestedField(removal.Object, "spec", "resource", field)
			Expect(k8sClient.Update(ctx, removal)).To(MatchError(ContainSubstring(message)))

			By("changing the field")
			Expect(unstructured.SetNestedField(obj.Object, changed, "spec", "resource", field)).To(Succeed())
			Expect(k8sClient.Update(ctx, obj)).To(MatchError(ContainSubstring(message)))
		},
		Entry("a string", "HostAggregate", map[string]any{}, "availabilityZone", "zone-a", "zone-b"),
		Entry("a boolean", "SecurityGroup", map[string]any{}, "stateful", true, false),
		Entry("an integer", "Flavor", map[string]any{"ram": int64(1024), "vcpus": int64(1), "disk": int64(1)}, "swap", int64(1), int64(2)),
		Entry("a set list", "Network", map[string]any{}, "availabilityZoneHints", []any{"zone-a"}, []any{"zone-b"}),
		Entry("an atomic list", "Network", map[string]any{}, "segments",
			[]any{map[string]any{"networkType": "flat", "physicalNetwork": "public"}},
			[]any{map[string]any{"networkType": "flat", "physicalNetwork": "private"}}),
		Entry("a map list", "Port", map[string]any{"networkRef": "net-a"}, "valueSpecs",
			[]any{map[string]any{"key": "spec", "value": "a"}},
			[]any{map[string]any{"key": "spec", "value": "b"}}),
		Entry("Server scheduler hints", "Server", map[string]any{
			"imageRef": "image-a", "flavorRef": "flavor-a", "ports": []any{},
		}, "schedulerHints", map[string]any{"serverGroupRef": "group-a"}, map[string]any{"serverGroupRef": "group-b"}),
		Entry("an object", "Image", map[string]any{"content": map[string]any{
			"diskFormat": "qcow2",
			"download":   map[string]any{"url": "https://example.com/image.qcow2"},
		}}, "properties",
			map[string]any{"hardware": map[string]any{"cpuCores": int64(1)}},
			map[string]any{"hardware": map[string]any{"cpuCores": int64(2)}}),
	)

	It("rejects changing a required field or removing an optional field via server-side apply", func(ctx context.Context) {
		volume := volumeStub(namespace)
		patch := baseVolumePatch(volume)
		patch.Spec.WithResource(testVolumeResource().WithAvailabilityZone("zone-a"))
		Expect(applyObj(ctx, volume, patch)).To(Succeed())

		patch.Spec.Resource.WithSize(2)
		Expect(applyObj(ctx, volume, patch)).To(MatchError(ContainSubstring("size is immutable")))

		patch.Spec.WithResource(testVolumeResource())
		Expect(applyObj(ctx, volume, patch)).To(MatchError(ContainSubstring("availabilityZone is immutable")))
	})

	DescribeTable("reject switching mutually exclusive fields",
		func(ctx context.Context, kind string, resource map[string]any, from, to string, value any) {
			obj := createManagedResource(ctx, kind, namespace.Name, "switch", resource)
			unstructured.RemoveNestedField(obj.Object, "spec", "resource", from)
			Expect(unstructured.SetNestedField(obj.Object, value, "spec", "resource", to)).To(Succeed())
			Expect(k8sClient.Update(ctx, obj)).To(MatchError(And(
				ContainSubstring(from+" is immutable"),
				ContainSubstring(to+" is immutable"),
			)))
		},
		Entry("Server boot source", "Server", map[string]any{
			"imageRef": "image-a", "flavorRef": "flavor-a", "ports": []any{},
		}, "imageRef", "bootVolume", map[string]any{"volumeRef": "volume-a"}),
		Entry("FloatingIP source", "FloatingIP", map[string]any{"floatingNetworkRef": "net-a"},
			"floatingNetworkRef", "floatingSubnetRef", "subnet-a"),
		Entry("Limit scope", "Limit", map[string]any{
			"projectRef": "project-a", "serviceRef": "service-a", "resourceName": "cores", "resourceLimit": int64(1),
		}, "projectRef", "domainRef", "domain-a"),
	)

	It("rejects removing the entire resource from an existing managed object", func(ctx context.Context) {
		obj := createManagedResource(ctx, "Network", namespace.Name, "managed", map[string]any{"projectRef": "project-a"})
		unstructured.RemoveNestedField(obj.Object, "spec", "resource")
		Expect(k8sClient.Update(ctx, obj)).To(MatchError(ContainSubstring("resource must be specified when policy is managed")))
	})
})
