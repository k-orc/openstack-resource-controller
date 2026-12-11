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
	"sort"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/controllers/generic/interfaces"
	"github.com/k-orc/openstack-resource-controller/v3/internal/controllers/generic/progress"
	orcerrors "github.com/k-orc/openstack-resource-controller/v3/internal/util/errors"
	orcapplyconfigv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/pkg/clients/applyconfiguration/api/v1alpha1"
)

// Snapshot statuses are not defined as constants in gophercloud.
const (
	SnapshotStatusAvailable     = "available"
	SnapshotStatusCreating      = "creating"
	SnapshotStatusDeleting      = "deleting"
	SnapshotStatusError         = "error"
	SnapshotStatusErrorDeleting = "error_deleting"
)

type volumesnapshotStatusWriter struct{}

type objectApplyT = orcapplyconfigv1alpha1.VolumeSnapshotApplyConfiguration
type statusApplyT = orcapplyconfigv1alpha1.VolumeSnapshotStatusApplyConfiguration

var _ interfaces.ResourceStatusWriter[*orcv1alpha1.VolumeSnapshot, *osResourceT, *objectApplyT, *statusApplyT] = volumesnapshotStatusWriter{}

func (volumesnapshotStatusWriter) GetApplyConfig(name, namespace string) *objectApplyT {
	return orcapplyconfigv1alpha1.VolumeSnapshot(name, namespace)
}

func (volumesnapshotStatusWriter) ResourceAvailableStatus(obj *orcv1alpha1.VolumeSnapshot, resource *osResourceT) (metav1.ConditionStatus, progress.ReconcileStatus) {
	if resource == nil {
		if obj.Status.ID == nil {
			return metav1.ConditionFalse, nil
		}
		return metav1.ConditionUnknown, nil
	}
	switch resource.Status {
	case SnapshotStatusAvailable:
		return metav1.ConditionTrue, nil
	case SnapshotStatusError:
		// Deleting an errored snapshot is valid. Do not let this pre-delete
		// observation suppress the deletion reconciler's polling request.
		if !obj.DeletionTimestamp.IsZero() {
			return metav1.ConditionFalse, nil
		}
		fallthrough
	case SnapshotStatusErrorDeleting:
		return metav1.ConditionFalse, progress.WrapError(orcerrors.Terminal(
			orcv1alpha1.ConditionReasonUnrecoverableError, "snapshot is in "+resource.Status+" status"))
	}
	return metav1.ConditionFalse, progress.WaitingOnOpenStack(progress.WaitingOnReady, volumesnapshotAvailablePollingPeriod)
}

func (volumesnapshotStatusWriter) ApplyResourceStatus(_ logr.Logger, resource *osResourceT, statusApply *statusApplyT) {
	resourceStatus := orcapplyconfigv1alpha1.VolumeSnapshotResourceStatus().
		WithName(resource.Name).
		WithVolumeID(resource.VolumeID).
		WithStatus(resource.Status).
		WithSize(int32(resource.Size))

	if resource.Description != "" {
		resourceStatus.WithDescription(resource.Description)
	}
	if resource.ProjectID != "" {
		resourceStatus.WithProjectID(resource.ProjectID)
	}
	if !resource.CreatedAt.IsZero() {
		resourceStatus.WithCreatedAt(metav1.NewTime(resource.CreatedAt))
	}
	if !resource.UpdatedAt.IsZero() {
		resourceStatus.WithUpdatedAt(metav1.NewTime(resource.UpdatedAt))
	}
	// Keep status deterministic even though OpenStack returns metadata as a map.
	keys := make([]string, 0, len(resource.Metadata))
	for key := range resource.Metadata {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		resourceStatus.WithMetadata(orcapplyconfigv1alpha1.VolumeMetadataStatus().
			WithName(key).WithValue(resource.Metadata[key]))
	}
	statusApply.WithResource(resourceStatus)
}
