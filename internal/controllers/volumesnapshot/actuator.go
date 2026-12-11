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

package volumesnapshot

import (
	"context"
	"iter"
	"strings"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/controllers/generic/interfaces"
	"github.com/k-orc/openstack-resource-controller/v3/internal/controllers/generic/progress"
	"github.com/k-orc/openstack-resource-controller/v3/internal/osclients"
	"github.com/k-orc/openstack-resource-controller/v3/internal/util/dependency"
	orcerrors "github.com/k-orc/openstack-resource-controller/v3/internal/util/errors"
)

type (
	osResourceT               = snapshots.Snapshot
	createResourceActuator    = interfaces.CreateResourceActuator[orcObjectPT, orcObjectT, filterT, osResourceT]
	deleteResourceActuator    = interfaces.DeleteResourceActuator[orcObjectPT, orcObjectT, osResourceT]
	reconcileResourceActuator = interfaces.ReconcileResourceActuator[orcObjectPT, osResourceT]
	resourceReconciler        = interfaces.ResourceReconciler[orcObjectPT, osResourceT]
	helperFactory             = interfaces.ResourceHelperFactory[orcObjectPT, orcObjectT, resourceSpecT, filterT, osResourceT]
)

const (
	volumesnapshotAvailablePollingPeriod = 15 * time.Second
	volumesnapshotDeletingPollingPeriod  = 15 * time.Second
)

type volumesnapshotActuator struct {
	osClient  osclients.VolumeSnapshotClient
	k8sClient client.Client
}

var _ createResourceActuator = volumesnapshotActuator{}
var _ deleteResourceActuator = volumesnapshotActuator{}
var _ reconcileResourceActuator = volumesnapshotActuator{}

func (volumesnapshotActuator) GetResourceID(osResource *osResourceT) string {
	return osResource.ID
}

func (actuator volumesnapshotActuator) GetOSResourceByID(ctx context.Context, id string) (*osResourceT, progress.ReconcileStatus) {
	resource, err := actuator.osClient.GetVolumeSnapshot(ctx, id)
	return resource, progress.WrapError(err)
}

func (actuator volumesnapshotActuator) ListOSResourcesForAdoption(ctx context.Context, obj orcObjectPT) (iter.Seq2[*osResourceT, error], bool) {
	resource := obj.Spec.Resource
	if resource == nil {
		return nil, false
	}

	// Adoption must not add deletion guards to the source volume.
	volume, rs := dependency.FetchDependency[*orcv1alpha1.Volume](
		ctx, actuator.k8sClient, obj.Namespace, &resource.VolumeRef, "Volume", orcv1alpha1.IsAvailable,
	)
	if adoptionErr := rs.GetError(); adoptionErr != nil {
		return func(yield func(*osResourceT, error) bool) { yield(nil, adoptionErr) }, true
	}
	if needsReschedule, _ := rs.NeedsReschedule(); needsReschedule {
		return nil, false
	}

	volumeID := *volume.Status.ID
	filters := []osclients.ResourceFilter[osResourceT]{func(snapshot *osResourceT) bool {
		return snapshot.VolumeID == volumeID
	}}
	if resource.Description != nil {
		filters = append(filters, func(snapshot *osResourceT) bool {
			return snapshot.Description == strings.TrimSpace(*resource.Description)
		})
	}
	// Metadata cannot be filtered server-side. Match requested entries while
	// allowing metadata added by OpenStack or other integrations.
	if len(resource.Metadata) > 0 {
		filters = append(filters, func(snapshot *osResourceT) bool {
			for _, metadata := range resource.Metadata {
				if value, ok := snapshot.Metadata[metadata.Name]; !ok || value != metadata.Value {
					return false
				}
			}
			return true
		})
	}
	listOpts := snapshots.ListOpts{
		Name:     strings.TrimSpace(getResourceName(obj)),
		VolumeID: volumeID,
	}
	return osclients.Filter(actuator.osClient.ListVolumeSnapshots(ctx, listOpts), filters...), true
}

func (actuator volumesnapshotActuator) ListOSResourcesForImport(ctx context.Context, obj orcObjectPT, filter filterT) (iter.Seq2[*osResourceT, error], progress.ReconcileStatus) {
	volume, rs := dependency.FetchDependency[*orcv1alpha1.Volume](
		ctx, actuator.k8sClient, obj.Namespace, filter.VolumeRef, "Volume", orcv1alpha1.IsAvailable,
	)
	if needsReschedule, _ := rs.NeedsReschedule(); needsReschedule {
		return nil, rs
	}

	var filters []osclients.ResourceFilter[osResourceT]
	volumeID := ptr.Deref(volume.Status.ID, "")
	if filter.VolumeRef != nil {
		filters = append(filters, func(snapshot *osResourceT) bool {
			return snapshot.VolumeID == volumeID
		})
	}
	// Cinder does not support server-side filtering by description.
	if filter.Description != nil {
		filters = append(filters, func(snapshot *osResourceT) bool {
			return snapshot.Description == *filter.Description
		})
	}
	listOpts := snapshots.ListOpts{
		Name:     string(ptr.Deref(filter.Name, "")),
		VolumeID: volumeID,
	}
	return osclients.Filter(actuator.osClient.ListVolumeSnapshots(ctx, listOpts), filters...), nil
}

func (actuator volumesnapshotActuator) CreateResource(ctx context.Context, obj orcObjectPT) (*osResourceT, progress.ReconcileStatus) {
	resource := obj.Spec.Resource
	volume, rs := volumeDependency.RequireDependency(ctx, actuator.k8sClient, obj, orcv1alpha1.IsAvailable)
	if needsReschedule, _ := rs.NeedsReschedule(); needsReschedule {
		return nil, rs
	}

	metadata := make(map[string]string, len(resource.Metadata))
	for _, entry := range resource.Metadata {
		metadata[entry.Name] = entry.Value
	}
	createOpts := snapshots.CreateOpts{
		Name:        strings.TrimSpace(getResourceName(obj)),
		Description: strings.TrimSpace(ptr.Deref(resource.Description, "")),
		VolumeID:    *volume.Status.ID,
		Force:       ptr.Deref(resource.Force, false),
		Metadata:    metadata,
	}
	osResource, err := actuator.osClient.CreateVolumeSnapshot(ctx, createOpts)
	if err != nil {
		if !orcerrors.IsRetryable(err) {
			err = orcerrors.Terminal(orcv1alpha1.ConditionReasonInvalidConfiguration, "invalid configuration creating resource: "+err.Error(), err)
		}
		return nil, progress.WrapError(err)
	}
	return osResource, nil
}

// The generic managed reconciliation path runs this after creation or adoption,
// but never during deletion. Adoption itself must remain read-only.
func (actuator volumesnapshotActuator) GetResourceReconcilers(ctx context.Context, obj orcObjectPT, _ *osResourceT, _ interfaces.ResourceController) ([]resourceReconciler, progress.ReconcileStatus) {
	if obj.Spec.Resource == nil {
		return nil, nil
	}
	_, rs := volumeDependency.RequireDependency(ctx, actuator.k8sClient, obj, orcv1alpha1.IsAvailable)
	return nil, rs
}

func (actuator volumesnapshotActuator) DeleteResource(ctx context.Context, _ orcObjectPT, resource *osResourceT) progress.ReconcileStatus {
	switch resource.Status {
	case SnapshotStatusDeleting:
		return progress.WaitingOnOpenStack(progress.WaitingOnDeletion, volumesnapshotDeletingPollingPeriod)
	case SnapshotStatusCreating:
		return progress.WaitingOnOpenStack(progress.WaitingOnReady, volumesnapshotAvailablePollingPeriod)
	case SnapshotStatusErrorDeleting:
		return progress.WrapError(orcerrors.Terminal(orcv1alpha1.ConditionReasonUnrecoverableError, "snapshot is in error_deleting status"))
	}
	// Snapshots in error can still be deleted normally.
	err := actuator.osClient.DeleteVolumeSnapshot(ctx, resource.ID)
	if err != nil && !orcerrors.IsRetryable(err) {
		err = orcerrors.Terminal(orcv1alpha1.ConditionReasonInvalidConfiguration, "invalid configuration deleting resource: "+err.Error(), err)
	}
	return progress.WrapError(err)
}

type volumesnapshotHelperFactory struct{}

var _ helperFactory = volumesnapshotHelperFactory{}

func newActuator(ctx context.Context, orcObject *orcv1alpha1.VolumeSnapshot, controller interfaces.ResourceController) (volumesnapshotActuator, progress.ReconcileStatus) {
	log := ctrl.LoggerFrom(ctx)
	_, rs := credentialsDependency.RequireDependencies(ctx, controller.GetK8sClient(), orcObject, func(*corev1.Secret) bool { return true })
	if needsReschedule, _ := rs.NeedsReschedule(); needsReschedule {
		return volumesnapshotActuator{}, rs
	}
	clientScope, err := controller.GetScopeFactory().NewClientScopeFromObject(ctx, controller.GetK8sClient(), log, orcObject)
	if err != nil {
		return volumesnapshotActuator{}, progress.WrapError(err)
	}
	osClient, err := clientScope.NewVolumeSnapshotClient()
	if err != nil {
		return volumesnapshotActuator{}, progress.WrapError(err)
	}
	return volumesnapshotActuator{osClient: osClient, k8sClient: controller.GetK8sClient()}, nil
}

func (volumesnapshotHelperFactory) NewAPIObjectAdapter(obj orcObjectPT) adapterI {
	return volumesnapshotAdapter{obj}
}

func (volumesnapshotHelperFactory) NewCreateActuator(ctx context.Context, obj orcObjectPT, controller interfaces.ResourceController) (createResourceActuator, progress.ReconcileStatus) {
	return newActuator(ctx, obj, controller)
}

func (volumesnapshotHelperFactory) NewDeleteActuator(ctx context.Context, obj orcObjectPT, controller interfaces.ResourceController) (deleteResourceActuator, progress.ReconcileStatus) {
	return newActuator(ctx, obj, controller)
}
