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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	applyconfigv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/pkg/clients/applyconfiguration/api/v1alpha1"
)

const (
	hostaggregateName = "hostaggregate"
	hostaggregateID   = "12345"
)

func hostaggregateStub(namespace *corev1.Namespace) *orcv1alpha1.HostAggregate {
	obj := &orcv1alpha1.HostAggregate{}
	obj.Name = hostaggregateName
	obj.Namespace = namespace.Name
	return obj
}

func testHostAggregateResource() *applyconfigv1alpha1.HostAggregateResourceSpecApplyConfiguration {
	return applyconfigv1alpha1.HostAggregateResourceSpec()
}

func baseHostAggregatePatch(obj client.Object) *applyconfigv1alpha1.HostAggregateApplyConfiguration {
	return applyconfigv1alpha1.HostAggregate(obj.GetName(), obj.GetNamespace()).
		WithSpec(applyconfigv1alpha1.HostAggregateSpec().
			WithCloudCredentialsRef(testCredentials()))
}

func testHostAggregateImport() *applyconfigv1alpha1.HostAggregateImportApplyConfiguration {
	return applyconfigv1alpha1.HostAggregateImport().WithID(hostaggregateID)
}

var _ = Describe("ORC HostAggregate API validations", func() {
	var namespace *corev1.Namespace
	BeforeEach(func() {
		namespace = createNamespace()
	})

	runManagementPolicyTests(func() *corev1.Namespace { return namespace }, managementPolicyTestArgs[*applyconfigv1alpha1.HostAggregateApplyConfiguration]{
		createObject: func(ns *corev1.Namespace) client.Object { return hostaggregateStub(ns) },
		basePatch: func(obj client.Object) *applyconfigv1alpha1.HostAggregateApplyConfiguration {
			return baseHostAggregatePatch(obj)
		},
		applyResource: func(p *applyconfigv1alpha1.HostAggregateApplyConfiguration) {
			p.Spec.WithResource(testHostAggregateResource())
		},
		applyImport: func(p *applyconfigv1alpha1.HostAggregateApplyConfiguration) {
			p.Spec.WithImport(testHostAggregateImport())
		},
		applyEmptyImport: func(p *applyconfigv1alpha1.HostAggregateApplyConfiguration) {
			p.Spec.WithImport(applyconfigv1alpha1.HostAggregateImport())
		},
		applyEmptyFilter: func(p *applyconfigv1alpha1.HostAggregateApplyConfiguration) {
			p.Spec.WithImport(applyconfigv1alpha1.HostAggregateImport().WithFilter(applyconfigv1alpha1.HostAggregateFilter()))
		},
		applyValidFilter: func(p *applyconfigv1alpha1.HostAggregateApplyConfiguration) {
			p.Spec.WithImport(applyconfigv1alpha1.HostAggregateImport().WithFilter(applyconfigv1alpha1.HostAggregateFilter().WithName("foo")))
		},
		applyManaged: func(p *applyconfigv1alpha1.HostAggregateApplyConfiguration) {
			p.Spec.WithManagementPolicy(orcv1alpha1.ManagementPolicyManaged)
		},
		applyUnmanaged: func(p *applyconfigv1alpha1.HostAggregateApplyConfiguration) {
			p.Spec.WithManagementPolicy(orcv1alpha1.ManagementPolicyUnmanaged)
		},
		applyManagedOptions: func(p *applyconfigv1alpha1.HostAggregateApplyConfiguration) {
			p.Spec.WithManagedOptions(applyconfigv1alpha1.ManagedOptions().WithOnDelete(orcv1alpha1.OnDeleteDetach))
		},
		getManagementPolicy: func(obj client.Object) orcv1alpha1.ManagementPolicy {
			return obj.(*orcv1alpha1.HostAggregate).Spec.ManagementPolicy
		},
		getOnDelete: func(obj client.Object) orcv1alpha1.OnDelete {
			return obj.(*orcv1alpha1.HostAggregate).Spec.ManagedOptions.OnDelete
		},
	})

	It("should have immutable AvailabilityZone", func(ctx context.Context) {
		obj := hostaggregateStub(namespace)
		patch := baseHostAggregatePatch(obj)
		patch.Spec.WithResource(testHostAggregateResource().
			WithAvailabilityZone("Zone"))
		Expect(applyObj(ctx, obj, patch)).To(Succeed())

		patch.Spec.WithResource(testHostAggregateResource().
			WithAvailabilityZone("Changed"))
		Expect(applyObj(ctx, obj, patch)).To(MatchError(ContainSubstring("availabilityZone is immutable")))
	})

	It("should reject an AvailiabilityZone with a colon", func(ctx context.Context) {
		obj := hostaggregateStub(namespace)
		patch := baseHostAggregatePatch(obj)
		patch.Spec.WithResource(testHostAggregateResource().
			WithAvailabilityZone("Zone:Zone"))
		Expect(applyObj(ctx, obj, patch)).NotTo(Succeed())
	})
})
