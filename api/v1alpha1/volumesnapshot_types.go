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

package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// VolumeSnapshotResourceSpec contains the desired state of the resource.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="VolumeSnapshotResourceSpec is immutable"
type VolumeSnapshotResourceSpec struct {
	// name will be the name of the snapshot. If not specified, the ORC object's name is used.
	// +optional
	Name *OpenStackName `json:"name,omitempty"`

	// description is a human-readable description of the snapshot.
	// +kubebuilder:validation:MinLength:=1
	// +kubebuilder:validation:MaxLength:=255
	// +optional
	Description *string `json:"description,omitempty"`

	// volumeRef references the ORC Volume from which to create the snapshot.
	// +required
	// +orc:kustomize:ref=Volume
	VolumeRef KubernetesNameRef `json:"volumeRef,omitempty"`

	// force permits creating a snapshot of an in-use volume. Defaults to false.
	// Such snapshots are crash-consistent, not necessarily application-consistent.
	// +optional
	Force *bool `json:"force,omitempty"`

	// metadata contains key and value pairs associated with the snapshot.
	// +kubebuilder:validation:MaxItems:=64
	// +listType=map
	// +listMapKey=name
	// +optional
	Metadata []VolumeSnapshotMetadata `json:"metadata,omitempty"`
}

// VolumeSnapshotMetadata contains a snapshot metadata key and value pair.
type VolumeSnapshotMetadata struct {
	// name is the name of the metadata.
	// +kubebuilder:validation:MinLength:=1
	// +kubebuilder:validation:MaxLength:=255
	// +required
	Name string `json:"name,omitempty"`

	// value is the value of the metadata. Empty values are permitted.
	// +kubebuilder:validation:MaxLength:=255
	// +required
	Value string `json:"value"`
}

// VolumeSnapshotFilter defines an existing resource by its properties.
// +kubebuilder:validation:MinProperties:=1
type VolumeSnapshotFilter struct {
	// name of the existing snapshot.
	// +optional
	Name *OpenStackName `json:"name,omitempty"`

	// description of the existing snapshot.
	// +kubebuilder:validation:MinLength:=1
	// +kubebuilder:validation:MaxLength:=255
	// +optional
	Description *string `json:"description,omitempty"`

	// volumeRef references the ORC Volume from which the snapshot was created.
	// +optional
	// +orc:kustomize:ref=Volume
	VolumeRef *KubernetesNameRef `json:"volumeRef,omitempty"`
}

// VolumeSnapshotResourceStatus represents the observed state of the resource.
type VolumeSnapshotResourceStatus struct {
	// name is the snapshot's human-readable name.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Name string `json:"name,omitempty"`

	// description is the snapshot's human-readable description.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Description string `json:"description,omitempty"`

	// volumeID is the ID of the source volume.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	VolumeID string `json:"volumeID,omitempty"`

	// status is the current OpenStack snapshot status.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Status string `json:"status,omitempty"`

	// size is the snapshot size in GiB.
	// +optional
	Size *int32 `json:"size,omitempty"`

	// createdAt is the time the snapshot was created.
	// +optional
	CreatedAt *metav1.Time `json:"createdAt,omitempty"`

	// updatedAt is the time the snapshot was last updated.
	// +optional
	UpdatedAt *metav1.Time `json:"updatedAt,omitempty"`

	// metadata contains the snapshot's key and value pairs.
	// +listType=atomic
	// +optional
	Metadata []VolumeMetadataStatus `json:"metadata,omitempty"` //nolint:kubeapilinter // Cinder does not bound observed snapshot metadata entry counts

	// projectID identifies the project owning the snapshot, when exposed by OpenStack.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	ProjectID string `json:"projectID,omitempty"`
}
