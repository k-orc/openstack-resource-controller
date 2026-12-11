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

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
)

func TestSnapshotGuardDependencyNotReady(t *testing.T) {
	for _, state := range []string{"missing", "unavailable", "get error"} {
		t.Run(state, func(t *testing.T) {
			obj, volume, base := snapshotTestObjects(t, state != "unavailable")
			wantErr := errors.New("temporary Kubernetes API failure")
			k8sClient := &snapshotGuardClient{Client: base}
			switch state {
			case "missing":
				if err := base.Delete(t.Context(), volume); err != nil {
					t.Fatal(err)
				}
			case "get error":
				k8sClient.getError = wantErr
			}
			actuator := volumesnapshotActuator{k8sClient: k8sClient}
			reconcilers, rs := actuator.GetResourceReconcilers(t.Context(), obj, &snapshots.Snapshot{ID: "adopted"}, nil)
			if len(reconcilers) != 0 {
				t.Fatalf("unexpected reconcilers: %v", reconcilers)
			}
			if wait, _ := rs.NeedsReschedule(); !wait {
				t.Fatal("must wait for source dependency before reporting adoption complete")
			}
			if state == "get error" && !errors.Is(rs.GetError(), wantErr) {
				t.Fatalf("lost lookup error: %v", rs.GetError())
			}
			if k8sClient.patches != 0 {
				t.Fatal("unready source must not acquire a guard")
			}
		})
	}
}
