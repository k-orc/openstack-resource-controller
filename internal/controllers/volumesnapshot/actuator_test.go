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
	"encoding/json"
	"errors"
	"iter"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"go.uber.org/mock/gomock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/controllers/generic/progress"
	"github.com/k-orc/openstack-resource-controller/v3/internal/osclients/mock"
	orcerrors "github.com/k-orc/openstack-resource-controller/v3/internal/util/errors"
)

func snapshotTestObjects(t *testing.T, available bool) (*orcv1alpha1.VolumeSnapshot, *orcv1alpha1.Volume, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := orcv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	obj := &orcv1alpha1.VolumeSnapshot{ObjectMeta: metav1.ObjectMeta{Name: "snapshot", Namespace: "namespace"}, Spec: orcv1alpha1.VolumeSnapshotSpec{Resource: &orcv1alpha1.VolumeSnapshotResourceSpec{VolumeRef: "volume"}}}
	volume := &orcv1alpha1.Volume{ObjectMeta: metav1.ObjectMeta{Name: "volume", Namespace: obj.Namespace}}
	if available {
		volume.Status.ID = ptr.To("volume-id")
		volume.Status.Conditions = []metav1.Condition{{Type: orcv1alpha1.ConditionAvailable, Status: metav1.ConditionTrue}}
	}
	return obj, volume, fake.NewClientBuilder().WithScheme(scheme).WithObjects(volume).Build()
}

// snapshotGuardClient implements only the finalizer SSA used by the dependency
// helper, because the fake client does not support apply patches.
type snapshotGuardClient struct {
	client.Client
	patches  int
	getError error
}

func (c *snapshotGuardClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if c.getError != nil {
		return c.getError
	}
	return c.Client.Get(ctx, key, obj, opts...)
}
func (c *snapshotGuardClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	data, err := patch.Data(obj)
	if err != nil {
		return err
	}
	var applied struct {
		Metadata struct {
			Finalizers []string `json:"finalizers"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(data, &applied); err != nil {
		return err
	}
	current := &orcv1alpha1.Volume{}
	if err := c.Client.Get(ctx, client.ObjectKeyFromObject(obj), current); err != nil {
		return err
	}
	for _, f := range applied.Metadata.Finalizers {
		if !slices.Contains(current.Finalizers, f) {
			current.Finalizers = append(current.Finalizers, f)
		}
	}
	c.patches++
	return c.Update(ctx, current)
}

func TestCreateResource(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(map[bool]string{false: "minimal", true: "full"}[full], func(t *testing.T) {
			obj, _, base := snapshotTestObjects(t, true)
			k8sClient := &snapshotGuardClient{Client: base}
			want := snapshots.CreateOpts{Name: obj.Name, VolumeID: "volume-id", Metadata: map[string]string{}}
			if full {
				obj.Spec.Resource.Name = ptr.To(orcv1alpha1.OpenStackName("  override  "))
				obj.Spec.Resource.Description = ptr.To("  description  ")
				obj.Spec.Resource.Force = ptr.To(true)
				obj.Spec.Resource.Metadata = []orcv1alpha1.VolumeSnapshotMetadata{{Name: "key", Value: "value"}, {Name: "other", Value: ""}}
				want.Name, want.Description, want.Force = "override", "description", true
				want.Metadata = map[string]string{"key": "value", "other": ""}
			}
			osClient := mock.NewMockVolumeSnapshotClient(gomock.NewController(t))
			expected := &snapshots.Snapshot{ID: "snapshot-id"}
			osClient.EXPECT().CreateVolumeSnapshot(t.Context(), want).Return(expected, nil)
			got, rs := (volumesnapshotActuator{osClient: osClient, k8sClient: k8sClient}).CreateResource(t.Context(), obj)
			if rs.GetError() != nil || got != expected {
				t.Fatalf("CreateResource = %v, %v", got, rs.GetError())
			}
			if k8sClient.patches != 1 {
				t.Fatalf("guard patches = %d", k8sClient.patches)
			}
		})
	}
}

func TestCreateResourceErrors(t *testing.T) {
	for _, code := range []int{400, 409, 500, 501, 503} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			obj, _, base := snapshotTestObjects(t, true)
			osClient := mock.NewMockVolumeSnapshotClient(gomock.NewController(t))
			osClient.EXPECT().CreateVolumeSnapshot(t.Context(), gomock.Any()).Return(nil, gophercloud.ErrUnexpectedResponseCode{Actual: code})
			got, rs := (volumesnapshotActuator{osClient: osClient, k8sClient: &snapshotGuardClient{Client: base}}).CreateResource(t.Context(), obj)
			var terminal *orcerrors.TerminalError
			if got != nil || rs.GetError() == nil || errors.As(rs.GetError(), &terminal) != (code == 409 || code == 501) {
				t.Fatalf("unexpected create result: %v, %v", got, rs.GetError())
			}
		})
	}
}

func TestSnapshotDependenciesNotReady(t *testing.T) {
	for _, state := range []string{"unavailable", "missing"} {
		t.Run(state, func(t *testing.T) {
			obj, volume, base := snapshotTestObjects(t, false)
			if state == "missing" {
				if err := base.Delete(t.Context(), volume); err != nil {
					t.Fatal(err)
				}
			}
			actuator := volumesnapshotActuator{osClient: mock.NewMockVolumeSnapshotClient(gomock.NewController(t)), k8sClient: &snapshotGuardClient{Client: base}}
			seq, ok := actuator.ListOSResourcesForAdoption(t.Context(), obj)
			if ok || seq != nil {
				t.Fatal("adoption should wait for volume")
			}
			if seq, rs := actuator.ListOSResourcesForImport(t.Context(), obj, filterT{VolumeRef: ptr.To(orcv1alpha1.KubernetesNameRef("volume"))}); seq != nil {
				t.Fatal("import should wait")
			} else if wait, _ := rs.NeedsReschedule(); !wait {
				t.Fatal("import should reschedule")
			}
			if got, rs := actuator.CreateResource(t.Context(), obj); got != nil {
				t.Fatal("creation should wait")
			} else if wait, _ := rs.NeedsReschedule(); !wait {
				t.Fatal("creation should reschedule")
			}
		})
	}
}

func TestSnapshotAdoptionGetError(t *testing.T) {
	obj, _, base := snapshotTestObjects(t, true)
	want := errors.New("temporary Kubernetes API failure")
	actuator := volumesnapshotActuator{osClient: mock.NewMockVolumeSnapshotClient(gomock.NewController(t)), k8sClient: &snapshotGuardClient{Client: base, getError: want}}
	seq, ok := actuator.ListOSResourcesForAdoption(t.Context(), obj)
	if !ok || seq == nil {
		t.Fatal("lookup error must prevent creation, not disable adoption")
	}
	count := 0
	for item, err := range seq {
		count++
		if item != nil || !errors.Is(err, want) {
			t.Fatalf("adoption = %v, %v", item, err)
		}
	}
	if count != 1 {
		t.Fatalf("error count = %d", count)
	}
}

func TestSnapshotLists(t *testing.T) {
	for _, adoption := range []bool{false, true} {
		for _, withVolume := range []bool{false, true} {
			if adoption && !withVolume {
				continue
			}
			obj, volume, k8sClient := snapshotTestObjects(t, true)
			osClient := mock.NewMockVolumeSnapshotClient(gomock.NewController(t))
			actuator := volumesnapshotActuator{osClient: osClient, k8sClient: k8sClient}
			obj.Spec.Resource.Description = ptr.To("wanted")
			filter := filterT{Name: ptr.To(orcv1alpha1.OpenStackName(obj.Name)), Description: ptr.To("wanted")}
			wantOpts := snapshots.ListOpts{Name: obj.Name}
			if withVolume {
				filter.VolumeRef = ptr.To(orcv1alpha1.KubernetesNameRef(volume.Name))
				wantOpts.VolumeID = "volume-id"
			}
			listErr := errors.New("list failed")
			seq := iter.Seq2[*snapshots.Snapshot, error](func(yield func(*snapshots.Snapshot, error) bool) {
				for _, candidate := range []*snapshots.Snapshot{{ID: "wrong", VolumeID: "volume-id", Description: "other"}, {ID: "wrong-volume", VolumeID: "another-volume", Description: "wanted"}, {ID: "match", VolumeID: "volume-id", Description: "wanted"}} {
					if !yield(candidate, nil) {
						return
					}
				}
				yield(nil, listErr)
			})
			osClient.EXPECT().ListVolumeSnapshots(t.Context(), wantOpts).Return(seq)
			var gotSeq iter.Seq2[*snapshots.Snapshot, error]
			if adoption {
				var ok bool
				gotSeq, ok = actuator.ListOSResourcesForAdoption(t.Context(), obj)
				if !ok {
					t.Fatal("expected adoption")
				}
			} else {
				seq, rs := actuator.ListOSResourcesForImport(t.Context(), obj, filter)
				if rs.GetError() != nil {
					t.Fatal(rs.GetError())
				}
				gotSeq = seq
			}
			var ids []string
			var gotErr error
			for item, err := range gotSeq {
				if err != nil {
					gotErr = err
				} else {
					ids = append(ids, item.ID)
				}
			}
			wantIDs := []string{"match"}
			if !withVolume {
				wantIDs = []string{"wrong-volume", "match"}
			}
			if !slices.Equal(ids, wantIDs) || !errors.Is(gotErr, listErr) {
				t.Fatalf("list = %v, %v", ids, gotErr)
			}
			current := &orcv1alpha1.Volume{}
			if err := k8sClient.Get(t.Context(), client.ObjectKeyFromObject(volume), current); err != nil {
				t.Fatal(err)
			}
			if len(current.Finalizers) != 0 {
				t.Fatalf("read-only lookup added finalizers: %v", current.Finalizers)
			}
		}
	}
}

func TestSnapshotAdoptionMetadata(t *testing.T) {
	obj, _, k8sClient := snapshotTestObjects(t, true)
	obj.Spec.Resource.Metadata = []orcv1alpha1.VolumeSnapshotMetadata{{Name: "key", Value: "value"}, {Name: "empty", Value: ""}}
	candidates := []*snapshots.Snapshot{
		{ID: "no metadata", VolumeID: "volume-id"},
		{ID: "missing empty", VolumeID: "volume-id", Metadata: map[string]string{"key": "value"}},
		{ID: "wrong value", VolumeID: "volume-id", Metadata: map[string]string{"key": "other", "empty": ""}},
		{ID: "exact", VolumeID: "volume-id", Metadata: map[string]string{"key": "value", "empty": ""}},
		{ID: "extra", VolumeID: "volume-id", Metadata: map[string]string{"key": "value", "empty": "", "extra": "allowed"}},
	}
	osClient := mock.NewMockVolumeSnapshotClient(gomock.NewController(t))
	osClient.EXPECT().ListVolumeSnapshots(t.Context(), snapshots.ListOpts{Name: obj.Name, VolumeID: "volume-id"}).Return(func(yield func(*snapshots.Snapshot, error) bool) {
		for _, candidate := range candidates {
			if !yield(candidate, nil) {
				return
			}
		}
	})
	got, ok := (volumesnapshotActuator{osClient: osClient, k8sClient: k8sClient}).ListOSResourcesForAdoption(t.Context(), obj)
	if !ok {
		t.Fatal("expected adoption")
	}
	var ids []string
	for item, err := range got {
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, item.ID)
	}
	if !slices.Equal(ids, []string{"exact", "extra"}) {
		t.Fatalf("metadata matches = %v", ids)
	}
}

func TestSnapshotImportWithoutOptionalFilters(t *testing.T) {
	obj, _, k8sClient := snapshotTestObjects(t, true)
	osClient := mock.NewMockVolumeSnapshotClient(gomock.NewController(t))
	seq := iter.Seq2[*snapshots.Snapshot, error](func(yield func(*snapshots.Snapshot, error) bool) {
		yield(&snapshots.Snapshot{ID: "any", Description: "any"}, nil)
	})
	osClient.EXPECT().ListVolumeSnapshots(t.Context(), snapshots.ListOpts{}).Return(seq)
	got, rs := (volumesnapshotActuator{osClient: osClient, k8sClient: k8sClient}).ListOSResourcesForImport(t.Context(), obj, filterT{})
	if rs.GetError() != nil {
		t.Fatal(rs.GetError())
	}
	count := 0
	for _, err := range got {
		if err != nil {
			t.Fatal(err)
		}
		count++
	}
	if count != 1 {
		t.Fatalf("got %d candidates", count)
	}
}

func TestSnapshotRecoveryAndGuard(t *testing.T) {
	obj, volume, base := snapshotTestObjects(t, true)
	obj.Spec.Resource.Name = ptr.To(orcv1alpha1.OpenStackName("  recovered  "))
	obj.Spec.Resource.Description = ptr.To("  description  ")
	osClient := mock.NewMockVolumeSnapshotClient(gomock.NewController(t))
	// Simulate a successful create whose returned ID was never persisted.
	created := &snapshots.Snapshot{ID: "created", VolumeID: "volume-id", Name: "recovered", Description: "description"}
	osClient.EXPECT().CreateVolumeSnapshot(t.Context(), snapshots.CreateOpts{Name: "recovered", Description: "description", VolumeID: "volume-id", Metadata: map[string]string{}}).Return(created, nil)
	creator := volumesnapshotActuator{osClient: osClient, k8sClient: &snapshotGuardClient{Client: base}}
	if _, rs := creator.CreateResource(t.Context(), obj); rs.GetError() != nil {
		t.Fatal(rs.GetError())
	}
	// Reset only the test's guard to independently exercise post-adoption acquisition.
	if err := base.Get(t.Context(), client.ObjectKeyFromObject(volume), volume); err != nil {
		t.Fatal(err)
	}
	volume.Finalizers = nil
	if err := base.Update(t.Context(), volume); err != nil {
		t.Fatal(err)
	}
	k8sClient := &snapshotGuardClient{Client: base}
	actuator := volumesnapshotActuator{osClient: osClient, k8sClient: k8sClient}
	osClient.EXPECT().ListVolumeSnapshots(t.Context(), snapshots.ListOpts{Name: "recovered", VolumeID: "volume-id"}).Return(func(yield func(*snapshots.Snapshot, error) bool) { yield(created, nil) })
	seq, ok := actuator.ListOSResourcesForAdoption(t.Context(), obj)
	if !ok {
		t.Fatal("expected recovery adoption")
	}
	count := 0
	for item, err := range seq {
		if err != nil || item.ID != created.ID {
			t.Fatalf("recovery = %v, %v", item, err)
		}
		count++
	}
	if count != 1 || k8sClient.patches != 0 {
		t.Fatalf("adoption count=%d guard patches=%d", count, k8sClient.patches)
	}
	reconcilers, rs := actuator.GetResourceReconcilers(t.Context(), obj, created, nil)
	if len(reconcilers) != 0 || rs.GetError() != nil {
		t.Fatalf("reconcilers = %v, %v", reconcilers, rs.GetError())
	}
	current := &orcv1alpha1.Volume{}
	if err := base.Get(t.Context(), client.ObjectKeyFromObject(volume), current); err != nil {
		t.Fatal(err)
	}
	if k8sClient.patches != 1 || !slices.Contains(current.Finalizers, finalizer) {
		t.Fatalf("guard not acquired: patches=%d finalizers=%v", k8sClient.patches, current.Finalizers)
	}
	if _, rs := actuator.GetResourceReconcilers(t.Context(), obj, created, nil); rs.GetError() != nil {
		t.Fatal(rs.GetError())
	}
	if k8sClient.patches != 1 {
		t.Fatal("guard acquisition is not idempotent")
	}
	obj.Spec.Resource = nil
	actuator.k8sClient = &snapshotGuardClient{Client: base, getError: errors.New("must not look up source on import-only object")}
	if _, rs := actuator.GetResourceReconcilers(t.Context(), obj, created, nil); rs.GetError() != nil {
		t.Fatal(rs.GetError())
	}
}

func TestSnapshotGetAndDelete(t *testing.T) {
	osClient := mock.NewMockVolumeSnapshotClient(gomock.NewController(t))
	actuator := volumesnapshotActuator{osClient: osClient}
	expected := &snapshots.Snapshot{ID: "id", Status: "available"}
	osClient.EXPECT().GetVolumeSnapshot(t.Context(), "id").Return(expected, nil)
	got, rs := actuator.GetOSResourceByID(t.Context(), "id")
	if !reflect.DeepEqual(got, expected) || rs.GetError() != nil || actuator.GetResourceID(got) != "id" {
		t.Fatal("unexpected get result")
	}
	apiErr := errors.New("API unavailable")
	osClient.EXPECT().GetVolumeSnapshot(t.Context(), "missing").Return(nil, apiErr)
	_, rs = actuator.GetOSResourceByID(t.Context(), "missing")
	if !errors.Is(rs.GetError(), apiErr) {
		t.Fatal("get lost error")
	}
	for _, tt := range []struct {
		status string
		want   progress.ReconcileStatus
	}{
		{"deleting", progress.WaitingOnOpenStack(progress.WaitingOnDeletion, volumesnapshotDeletingPollingPeriod)},
		{"creating", progress.WaitingOnOpenStack(progress.WaitingOnReady, volumesnapshotAvailablePollingPeriod)},
	} {
		rs = actuator.DeleteResource(t.Context(), nil, &snapshots.Snapshot{ID: "id", Status: tt.status})
		if rs.GetRequeue() != tt.want.GetRequeue() || !slices.Equal(rs.GetProgressMessages(), tt.want.GetProgressMessages()) || rs.GetError() != nil {
			t.Fatalf("deletion while %s: requeue = %v, messages = %v, error = %v; want requeue = %v, messages = %v", tt.status, rs.GetRequeue(), rs.GetProgressMessages(), rs.GetError(), tt.want.GetRequeue(), tt.want.GetProgressMessages())
		}
	}
	rs = actuator.DeleteResource(t.Context(), nil, &snapshots.Snapshot{ID: "id", Status: "error_deleting"})
	var terminal *orcerrors.TerminalError
	if !errors.As(rs.GetError(), &terminal) || rs.GetRequeue() > 0 {
		t.Fatalf("error_deleting must be terminal: %v", rs.GetError())
	}
	for _, status := range []string{"available", "error"} {
		osClient.EXPECT().DeleteVolumeSnapshot(t.Context(), "id").Return(nil)
		if rs := actuator.DeleteResource(t.Context(), nil, &snapshots.Snapshot{ID: "id", Status: status}); rs.GetError() != nil {
			t.Fatal(rs.GetError())
		}
	}
	osClient.EXPECT().DeleteVolumeSnapshot(t.Context(), "id").Return(apiErr)
	if rs := actuator.DeleteResource(t.Context(), nil, expected); !errors.Is(rs.GetError(), apiErr) {
		t.Fatal("delete lost error")
	}
}
