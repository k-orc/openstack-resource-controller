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
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/util/applyconfigs"
	applyconfigv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/pkg/clients/applyconfiguration/api/v1alpha1"
)

const (
	volumesnapshotName = "volumesnapshot"
	volumesnapshotID   = "265c9e4f-0f5a-46e4-9f3f-fb8de25ae120"
)

func volumesnapshotStub(namespace *corev1.Namespace) *orcv1alpha1.VolumeSnapshot {
	obj := &orcv1alpha1.VolumeSnapshot{}
	obj.Name, obj.Namespace = volumesnapshotName, namespace.Name
	return obj
}
func testVolumeSnapshotResource() *applyconfigv1alpha1.VolumeSnapshotResourceSpecApplyConfiguration {
	return applyconfigv1alpha1.VolumeSnapshotResourceSpec().WithVolumeRef("volume")
}
func baseVolumeSnapshotPatch(obj client.Object) *applyconfigv1alpha1.VolumeSnapshotApplyConfiguration {
	return applyconfigv1alpha1.VolumeSnapshot(obj.GetName(), obj.GetNamespace()).WithSpec(applyconfigv1alpha1.VolumeSnapshotSpec().WithCloudCredentialsRef(testCredentials()))
}
func testVolumeSnapshotImport() *applyconfigv1alpha1.VolumeSnapshotImportApplyConfiguration {
	return applyconfigv1alpha1.VolumeSnapshotImport().WithID(volumesnapshotID)
}

var _ = Describe("ORC VolumeSnapshot API validations", func() {
	var namespace *corev1.Namespace
	BeforeEach(func() { namespace = createNamespace() })
	runManagementPolicyTests(func() *corev1.Namespace { return namespace }, managementPolicyTestArgs[*applyconfigv1alpha1.VolumeSnapshotApplyConfiguration]{
		createObject: func(ns *corev1.Namespace) client.Object { return volumesnapshotStub(ns) },
		basePatch:    baseVolumeSnapshotPatch,
		applyResource: func(p *applyconfigv1alpha1.VolumeSnapshotApplyConfiguration) {
			p.Spec.WithResource(testVolumeSnapshotResource())
		},
		applyImport: func(p *applyconfigv1alpha1.VolumeSnapshotApplyConfiguration) {
			p.Spec.WithImport(testVolumeSnapshotImport())
		},
		applyEmptyImport: func(p *applyconfigv1alpha1.VolumeSnapshotApplyConfiguration) {
			p.Spec.WithImport(applyconfigv1alpha1.VolumeSnapshotImport())
		},
		applyEmptyFilter: func(p *applyconfigv1alpha1.VolumeSnapshotApplyConfiguration) {
			p.Spec.WithImport(applyconfigv1alpha1.VolumeSnapshotImport().WithFilter(applyconfigv1alpha1.VolumeSnapshotFilter()))
		},
		applyValidFilter: func(p *applyconfigv1alpha1.VolumeSnapshotApplyConfiguration) {
			p.Spec.WithImport(applyconfigv1alpha1.VolumeSnapshotImport().WithFilter(applyconfigv1alpha1.VolumeSnapshotFilter().WithName("foo")))
		},
		applyManaged: func(p *applyconfigv1alpha1.VolumeSnapshotApplyConfiguration) {
			p.Spec.WithManagementPolicy(orcv1alpha1.ManagementPolicyManaged)
		},
		applyUnmanaged: func(p *applyconfigv1alpha1.VolumeSnapshotApplyConfiguration) {
			p.Spec.WithManagementPolicy(orcv1alpha1.ManagementPolicyUnmanaged)
		},
		applyManagedOptions: func(p *applyconfigv1alpha1.VolumeSnapshotApplyConfiguration) {
			p.Spec.WithManagedOptions(applyconfigv1alpha1.ManagedOptions().WithOnDelete(orcv1alpha1.OnDeleteDetach))
		},
		getManagementPolicy: func(obj client.Object) orcv1alpha1.ManagementPolicy {
			return obj.(*orcv1alpha1.VolumeSnapshot).Spec.ManagementPolicy
		},
		getOnDelete: func(obj client.Object) orcv1alpha1.OnDelete {
			return obj.(*orcv1alpha1.VolumeSnapshot).Spec.ManagedOptions.OnDelete
		},
	})
	It("requires volumeRef", func(ctx context.Context) {
		obj := volumesnapshotStub(namespace)
		patch := baseVolumeSnapshotPatch(obj)
		patch.Spec.WithResource(applyconfigv1alpha1.VolumeSnapshotResourceSpec())
		Expect(applyObj(ctx, obj, patch)).NotTo(Succeed())
	})
	It("accepts all creation fields", func(ctx context.Context) {
		obj := volumesnapshotStub(namespace)
		patch := baseVolumeSnapshotPatch(obj)
		patch.Spec.WithResource(testVolumeSnapshotResource().WithName("snapshot").WithDescription("description").WithForce(true).WithMetadata(applyconfigv1alpha1.VolumeSnapshotMetadata().WithName("key").WithValue("value")))
		Expect(applyObj(ctx, obj, patch)).To(Succeed())
	})
	DescribeTable("keeps every resource field immutable", func(ctx context.Context, mutate func(*applyconfigv1alpha1.VolumeSnapshotResourceSpecApplyConfiguration)) {
		obj := volumesnapshotStub(namespace)
		patch := baseVolumeSnapshotPatch(obj)
		original := testVolumeSnapshotResource().WithName("original").WithDescription("description").WithForce(false).WithMetadata(applyconfigv1alpha1.VolumeSnapshotMetadata().WithName("key").WithValue("value"))
		patch.Spec.WithResource(original)
		Expect(applyObj(ctx, obj, patch)).To(Succeed())
		mutate(original)
		Expect(applyObj(ctx, obj, patch)).To(MatchError(ContainSubstring("immutable")))
	},
		Entry("name", func(r *applyconfigv1alpha1.VolumeSnapshotResourceSpecApplyConfiguration) { r.WithName("changed") }),
		Entry("description", func(r *applyconfigv1alpha1.VolumeSnapshotResourceSpecApplyConfiguration) {
			r.WithDescription("changed")
		}),
		Entry("volumeRef", func(r *applyconfigv1alpha1.VolumeSnapshotResourceSpecApplyConfiguration) { r.WithVolumeRef("other") }),
		Entry("force", func(r *applyconfigv1alpha1.VolumeSnapshotResourceSpecApplyConfiguration) { r.WithForce(true) }),
		Entry("metadata", func(r *applyconfigv1alpha1.VolumeSnapshotResourceSpecApplyConfiguration) {
			r.Metadata[0].WithValue("changed")
		}),
		Entry("removing optional fields", func(r *applyconfigv1alpha1.VolumeSnapshotResourceSpecApplyConfiguration) {
			r.Name = nil
			r.Description = nil
			r.Force = nil
			r.Metadata = nil
		}),
	)
	DescribeTable("rejects invalid volume references", func(ctx context.Context, ref string) {
		obj := volumesnapshotStub(namespace)
		patch := baseVolumeSnapshotPatch(obj)
		patch.Spec.WithResource(testVolumeSnapshotResource().WithVolumeRef(orcv1alpha1.KubernetesNameRef(ref)))
		Expect(applyObj(ctx, obj, patch)).NotTo(Succeed())
	}, Entry("empty", ""), Entry("too long", strings.Repeat("a", 254)))
	DescribeTable("accepts independent import filters", func(ctx context.Context, filter *applyconfigv1alpha1.VolumeSnapshotFilterApplyConfiguration) {
		obj := volumesnapshotStub(namespace)
		patch := baseVolumeSnapshotPatch(obj)
		patch.Spec.WithManagementPolicy(orcv1alpha1.ManagementPolicyUnmanaged).WithImport(applyconfigv1alpha1.VolumeSnapshotImport().WithFilter(filter))
		Expect(applyObj(ctx, obj, patch)).To(Succeed())
	}, Entry("name", applyconfigv1alpha1.VolumeSnapshotFilter().WithName("snapshot")), Entry("description", applyconfigv1alpha1.VolumeSnapshotFilter().WithDescription("description")), Entry("volume", applyconfigv1alpha1.VolumeSnapshotFilter().WithVolumeRef("volume")))
	It("rejects duplicate metadata names", func(ctx context.Context) {
		obj := volumesnapshotStub(namespace)
		patch := baseVolumeSnapshotPatch(obj)
		patch.Spec.WithResource(testVolumeSnapshotResource().WithMetadata(applyconfigv1alpha1.VolumeSnapshotMetadata().WithName("duplicate").WithValue("one"), applyconfigv1alpha1.VolumeSnapshotMetadata().WithName("duplicate").WithValue("two")))
		Expect(applyObj(ctx, obj, patch)).NotTo(Succeed())
	})
	DescribeTable("rejects invalid metadata", func(ctx context.Context, metadata *applyconfigv1alpha1.VolumeSnapshotMetadataApplyConfiguration) {
		obj := volumesnapshotStub(namespace)
		patch := baseVolumeSnapshotPatch(obj)
		patch.Spec.WithResource(testVolumeSnapshotResource().WithMetadata(metadata))
		Expect(applyObj(ctx, obj, patch)).NotTo(Succeed())
	},
		Entry("empty name", applyconfigv1alpha1.VolumeSnapshotMetadata().WithName("").WithValue("value")),
		Entry("missing name", applyconfigv1alpha1.VolumeSnapshotMetadata().WithValue("value")),
		Entry("long name", applyconfigv1alpha1.VolumeSnapshotMetadata().WithName(strings.Repeat("a", 256)).WithValue("value")),
		Entry("missing value", applyconfigv1alpha1.VolumeSnapshotMetadata().WithName("key")),
		Entry("long value", applyconfigv1alpha1.VolumeSnapshotMetadata().WithName("key").WithValue(strings.Repeat("a", 256))),
	)
	DescribeTable("accepts valid metadata", func(ctx context.Context, name, value string) {
		obj := volumesnapshotStub(namespace)
		patch := baseVolumeSnapshotPatch(obj)
		patch.Spec.WithResource(testVolumeSnapshotResource().WithMetadata(applyconfigv1alpha1.VolumeSnapshotMetadata().WithName(name).WithValue(value)))
		Expect(applyObj(ctx, obj, patch)).To(Succeed())
	},
		Entry("empty value", "key", ""),
		Entry("maximum lengths", strings.Repeat("a", 255), strings.Repeat("b", 255)),
	)
	It("accepts more than 64 observed metadata entries", func(ctx context.Context) {
		obj := volumesnapshotStub(namespace)
		patch := baseVolumeSnapshotPatch(obj)
		patch.Spec.WithManagementPolicy(orcv1alpha1.ManagementPolicyUnmanaged).WithImport(testVolumeSnapshotImport())
		Expect(applyObj(ctx, obj, patch)).To(Succeed())

		resourceStatus := applyconfigv1alpha1.VolumeSnapshotResourceStatus()
		for i := range 65 {
			resourceStatus.WithMetadata(applyconfigv1alpha1.VolumeMetadataStatus().WithName(fmt.Sprintf("key-%d", i)).WithValue("value"))
		}
		statusPatch := applyconfigv1alpha1.VolumeSnapshot(obj.Name, obj.Namespace).
			WithStatus(applyconfigv1alpha1.VolumeSnapshotStatus().WithResource(resourceStatus))
		Expect(k8sClient.Status().Patch(ctx, obj, applyconfigs.Patch(types.ApplyPatchType, statusPatch), client.ForceOwnership, client.FieldOwner("capo-apivalidations"))).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), obj)).To(Succeed())
		Expect(obj.Status.Resource.Metadata).To(HaveLen(65))
	})
})
