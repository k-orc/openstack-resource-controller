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
	"errors"
	"testing"

	"github.com/go-logr/logr"
	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/controllers/generic/progress"
	orcerrors "github.com/k-orc/openstack-resource-controller/v3/internal/util/errors"
	apply "github.com/k-orc/openstack-resource-controller/v3/pkg/clients/applyconfiguration/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

func TestResourceAvailableStatus(t *testing.T) {
	for _, tc := range []struct {
		name           string
		resource       *osResourceT
		id             *string
		want           metav1.ConditionStatus
		poll, terminal bool
		deleting       bool
	}{
		{name: "not created", want: metav1.ConditionFalse},
		{name: "observation failed", id: ptr.To("id"), want: metav1.ConditionUnknown},
		{name: "available", resource: &osResourceT{Status: "available"}, want: metav1.ConditionTrue},
		{name: "creating", resource: &osResourceT{Status: "creating"}, want: metav1.ConditionFalse, poll: true},
		{name: "deleting", resource: &osResourceT{Status: "deleting"}, want: metav1.ConditionFalse, poll: true},
		{name: "in-use is not available", resource: &osResourceT{Status: "in-use"}, want: metav1.ConditionFalse, poll: true},
		{name: "error", resource: &osResourceT{Status: "error"}, want: metav1.ConditionFalse, terminal: true},
		{name: "error during object deletion", resource: &osResourceT{Status: "error"}, deleting: true, want: metav1.ConditionFalse},
		{name: "error deleting", resource: &osResourceT{Status: "error_deleting"}, want: metav1.ConditionFalse, terminal: true},
		{name: "error deleting during object deletion", resource: &osResourceT{Status: "error_deleting"}, deleting: true, want: metav1.ConditionFalse, terminal: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := &orcv1alpha1.VolumeSnapshot{}
			obj.Status.ID = tc.id
			if tc.deleting {
				obj.DeletionTimestamp = ptr.To(metav1.Now())
			}
			got, rs := (volumesnapshotStatusWriter{}).ResourceAvailableStatus(obj, tc.resource)
			if got != tc.want {
				t.Fatalf("availability = %s, want %s", got, tc.want)
			}
			if (rs.GetRequeue() > 0) != tc.poll {
				t.Fatalf("unexpected polling interval: %v", rs.GetRequeue())
			}
			var terminal *orcerrors.TerminalError
			if errors.As(rs.GetError(), &terminal) != tc.terminal {
				t.Fatalf("unexpected error: %v", rs.GetError())
			}
		})
	}
}

func TestErroredSnapshotDeletionPreservesRequeue(t *testing.T) {
	obj := &orcv1alpha1.VolumeSnapshot{
		ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: ptr.To(metav1.Now())},
	}
	_, availableStatus := (volumesnapshotStatusWriter{}).ResourceAvailableStatus(obj, &osResourceT{Status: SnapshotStatusError})

	// The generic reconciler merges the pre-delete observation after requesting deletion.
	rs := progress.WaitingOnOpenStack(progress.WaitingOnDeletion, volumesnapshotDeletingPollingPeriod).
		WithReconcileStatus(availableStatus)
	result, err := rs.Return(logr.Discard())
	if err != nil {
		t.Fatalf("unexpected reconcile error: %v", err)
	}
	if result.RequeueAfter != volumesnapshotDeletingPollingPeriod {
		t.Fatalf("requeue after = %v, want %v", result.RequeueAfter, volumesnapshotDeletingPollingPeriod)
	}
}

func TestApplyResourceStatus(t *testing.T) {
	status := apply.VolumeSnapshotStatus()
	(volumesnapshotStatusWriter{}).ApplyResourceStatus(logr.Discard(), &osResourceT{
		Name: "snapshot", VolumeID: "volume-id", Description: "description", Status: "available", Size: 2,
		Metadata: map[string]string{"zebra": "last", "alpha": ""},
	}, status)
	if status.Resource == nil {
		t.Fatal("resource status not set")
	}
	if ptr.Deref(status.Resource.Name, "") != "snapshot" || ptr.Deref(status.Resource.VolumeID, "") != "volume-id" || ptr.Deref(status.Resource.Description, "") != "description" {
		t.Fatalf("unexpected resource status: %+v", status.Resource)
	}
	if ptr.Deref(status.Resource.Status, "") != "available" || ptr.Deref(status.Resource.Size, 0) != 2 {
		t.Fatalf("unexpected snapshot state: %+v", status.Resource)
	}
	if len(status.Resource.Metadata) != 2 {
		t.Fatalf("metadata = %+v", status.Resource.Metadata)
	}
	for i, want := range []orcv1alpha1.VolumeMetadataStatus{{Name: "alpha", Value: ""}, {Name: "zebra", Value: "last"}} {
		got := status.Resource.Metadata[i]
		if got.Name == nil || got.Value == nil || *got.Name != want.Name || *got.Value != want.Value {
			t.Fatalf("metadata[%d] = %+v, want %+v", i, got, want)
		}
	}
}
