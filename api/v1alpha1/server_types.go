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

// +kubebuilder:validation:MinLength:=1
// +kubebuilder:validation:MaxLength:=80
type ServerTag string

type FilterByServerTags struct {
	// tags is a list of tags to filter by. If specified, the resource must
	// have all of the tags specified to be included in the result.
	// +listType=set
	// +optional
	// +kubebuilder:validation:MaxItems:=50
	Tags []ServerTag `json:"tags,omitempty"`

	// tagsAny is a list of tags to filter by. If specified, the resource
	// must have at least one of the tags specified to be included in the
	// result.
	// +listType=set
	// +optional
	// +kubebuilder:validation:MaxItems:=50
	TagsAny []ServerTag `json:"tagsAny,omitempty"`

	// notTags is a list of tags to filter by. If specified, resources which
	// contain all of the given tags will be excluded from the result.
	// +listType=set
	// +optional
	// +kubebuilder:validation:MaxItems:=50
	NotTags []ServerTag `json:"notTags,omitempty"`

	// notTagsAny is a list of tags to filter by. If specified, resources
	// which contain any of the given tags will be excluded from the result.
	// +listType=set
	// +optional
	// +kubebuilder:validation:MaxItems:=50
	NotTagsAny []ServerTag `json:"notTagsAny,omitempty"`
}

// +kubebuilder:validation:MinProperties:=1
// +kubebuilder:validation:MaxProperties:=1
type ServerPortSpec struct {
	// portRef is a reference to a Port object. Server creation will wait for
	// this port to be created and available.
	// +optional
	// +orc:kustomize:ref=Port
	PortRef *KubernetesNameRef `json:"portRef,omitempty"`
}

// ServerBootVolumeSpec defines the boot volume for boot-from-volume server creation.
// When specified, the server boots from this volume instead of an image.
type ServerBootVolumeSpec struct {
	// volumeRef is a reference to a Volume object. The volume must be
	// bootable (created from an image) and available before server creation.
	// +required
	// +orc:kustomize:ref=Volume
	VolumeRef KubernetesNameRef `json:"volumeRef,omitempty"`

	// tag is the device tag applied to the volume.
	// +kubebuilder:validation:MaxLength:=255
	// +optional
	Tag *string `json:"tag,omitempty"`
}

// +kubebuilder:validation:MinProperties:=1
type ServerVolumeSpec struct {
	// volumeRef is a reference to a Volume object. Server creation will wait for
	// this volume to be created and available.
	// +required
	// +orc:kustomize:ref=Volume
	VolumeRef KubernetesNameRef `json:"volumeRef,omitempty"`

	// device is the name of the device, such as `/dev/vdb`.
	// Omit for auto-assignment
	// +kubebuilder:validation:MaxLength:=255
	// +optional
	Device *string `json:"device,omitempty"`
}

type ServerVolumeStatus struct {
	// id is the ID of a volume attached to the server.
	// +kubebuilder:validation:MaxLength:=1024
	// +optional
	ID string `json:"id,omitempty"`
}

type ServerInterfaceFixedIP struct {
	// ipAddress is the IP address assigned to the port.
	// +kubebuilder:validation:MaxLength:=1024
	// +optional
	IPAddress string `json:"ipAddress,omitempty"`

	// subnetID is the ID of the subnet from which the IP address is allocated.
	// +kubebuilder:validation:MaxLength:=1024
	// +optional
	SubnetID string `json:"subnetID,omitempty"`
}

type ServerInterfaceStatus struct {
	// portID is the ID of a port attached to the server.
	// +kubebuilder:validation:MaxLength:=1024
	// +optional
	PortID string `json:"portID,omitempty"`

	// netID is the ID of the network to which the interface is attached.
	// +kubebuilder:validation:MaxLength:=1024
	// +optional
	NetID string `json:"netID,omitempty"`

	// macAddr is the MAC address of the interface.
	// +kubebuilder:validation:MaxLength:=1024
	// +optional
	MACAddr string `json:"macAddr,omitempty"`

	// portState is the state of the port (e.g., ACTIVE, DOWN).
	// +kubebuilder:validation:MaxLength:=1024
	// +optional
	PortState string `json:"portState,omitempty"`

	// fixedIPs is the list of fixed IP addresses assigned to the interface.
	// +kubebuilder:validation:MaxItems:=32
	// +listType=atomic
	// +optional
	FixedIPs []ServerInterfaceFixedIP `json:"fixedIPs,omitempty"`
}

// ServerResourceSpec contains the desired state of a server
// +kubebuilder:validation:XValidation:rule="has(self.imageRef) || has(self.bootVolume)",message="either imageRef or bootVolume must be specified"
// +kubebuilder:validation:XValidation:rule="!(has(self.imageRef) && has(self.bootVolume))",message="imageRef and bootVolume are mutually exclusive"
// +kubebuilder:validation:XValidation:rule="!has(self.serverGroupRef) || !has(self.schedulerHints) || !has(self.schedulerHints.serverGroupRef)",message="serverGroupRef and schedulerHints.serverGroupRef are mutually exclusive"
//
// The deprecated reference may be restored after v3.0.0-pre1 pruned it.
// It may migrate with the same value into schedulerHints if no hints were set.
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.serverGroupRef) || (has(self.serverGroupRef) ? self.serverGroupRef == oldSelf.serverGroupRef : has(self.schedulerHints) && has(self.schedulerHints.serverGroupRef) && self.schedulerHints.serverGroupRef == oldSelf.serverGroupRef)",message="serverGroupRef is immutable",fieldPath=".serverGroupRef"
// +kubebuilder:validation:XValidation:rule="has(oldSelf.schedulerHints) ? (has(self.schedulerHints) && self.schedulerHints == oldSelf.schedulerHints) : (!has(self.schedulerHints) || (has(oldSelf.serverGroupRef) && !has(self.serverGroupRef) && has(self.schedulerHints.serverGroupRef) && !has(self.schedulerHints.differentHostServerRefs) && !has(self.schedulerHints.sameHostServerRefs) && !has(self.schedulerHints.query) && !has(self.schedulerHints.targetCell) && !has(self.schedulerHints.differentCell) && !has(self.schedulerHints.buildNearHostIP) && !has(self.schedulerHints.additionalProperties)))",message="schedulerHints is immutable",fieldPath=".schedulerHints"
type ServerResourceSpec struct {
	// name will be the name of the created resource. If not specified, the
	// name of the ORC object will be used.
	// +optional
	Name *OpenStackName `json:"name,omitempty"`

	// imageRef references the image to use for the server instance.
	// This field is required unless bootVolume is specified for boot-from-volume.
	// +optional
	// +orc:kustomize:ref=Image
	// +orc:immutableOnCreate
	ImageRef *KubernetesNameRef `json:"imageRef,omitempty"`

	// flavorRef references the flavor to use for the server instance.
	// +required
	// +orc:immutableOnCreate
	// +orc:kustomize:ref=Flavor
	FlavorRef KubernetesNameRef `json:"flavorRef,omitempty"`

	// bootVolume specifies a volume to boot from instead of an image.
	// When specified, imageRef must be omitted. The volume must be
	// bootable (created from an image using imageRef in the Volume spec).
	// +optional
	// +orc:immutableOnCreate
	BootVolume *ServerBootVolumeSpec `json:"bootVolume,omitempty"`

	// userData specifies data which will be made available to the server at
	// boot time, either via the metadata service or a config drive. It is
	// typically read by a configuration service such as cloud-init or ignition.
	// +optional
	// +orc:immutableOnCreate
	UserData *UserDataSpec `json:"userData,omitempty"`

	// ports defines a list of ports which will be attached to the server.
	// +kubebuilder:validation:MaxItems:=64
	// +listType=atomic
	// +required
	Ports []ServerPortSpec `json:"ports,omitempty"`

	// volumes is a list of volumes attached to the server.
	// +kubebuilder:validation:MaxItems:=64
	// +listType=atomic
	// +optional
	Volumes []ServerVolumeSpec `json:"volumes,omitempty"`

	// serverGroupRef is a reference to a ServerGroup object. The server
	// will be created in the server group. It is mutually exclusive with
	// schedulerHints.serverGroupRef.
	//
	// Deprecated: use schedulerHints.serverGroupRef instead. This field is
	// retained for compatibility with manifests written for ORC v2.
	// +optional
	// +orc:kustomize:ref=ServerGroup
	ServerGroupRef *KubernetesNameRef `json:"serverGroupRef,omitempty"`

	// availabilityZone is the availability zone in which to create the server.
	// +kubebuilder:validation:MaxLength=255
	// +optional
	// +orc:immutableOnCreate
	AvailabilityZone string `json:"availabilityZone,omitempty"`

	// keypairRef is a reference to a KeyPair object. The server will be
	// created with this keypair for SSH access.
	// +optional
	// +orc:kustomize:ref=KeyPair
	// +orc:immutableOnCreate
	KeypairRef *KubernetesNameRef `json:"keypairRef,omitempty"`

	// tags is a list of tags which will be applied to the server.
	// +kubebuilder:validation:MaxItems:=50
	// +listType=set
	// +optional
	Tags []ServerTag `json:"tags,omitempty"`

	// metadata is a list of metadata key-value pairs which will be set on the server.
	// +kubebuilder:validation:MaxItems:=128
	// +listType=atomic
	// +optional
	Metadata []ServerMetadata `json:"metadata,omitempty"`

	// configDrive specifies whether to attach a config drive to the server.
	// When true, configuration data will be available via a special drive
	// instead of the metadata service.
	// +optional
	// +orc:immutableOnCreate
	ConfigDrive *bool `json:"configDrive,omitempty"`

	// schedulerHints provides hints to the Nova scheduler for server placement.
	// +optional
	SchedulerHints *ServerSchedulerHints `json:"schedulerHints,omitempty"`
}

// ServerMetadata represents a key-value pair for server metadata.
type ServerMetadata struct {
	// key is the metadata key.
	// +kubebuilder:validation:MinLength:=1
	// +kubebuilder:validation:MaxLength:=255
	// +required
	Key string `json:"key,omitempty"`

	// value is the metadata value.
	// +kubebuilder:validation:MaxLength:=255
	// +kubebuilder:validation:MinLength:=1
	// +required
	Value string `json:"value,omitempty"`
}

// ServerSchedulerHints provides hints to the Nova scheduler for server placement.
type ServerSchedulerHints struct {
	// Exclude new hints from the serverGroupRef migration rule on ServerResourceSpec.

	// serverGroupRef is a reference to a ServerGroup object. The server will be
	// scheduled on a host in the specified server group. It is mutually
	// exclusive with the deprecated spec.resource.serverGroupRef.
	// +optional
	// +orc:kustomize:ref=ServerGroup
	ServerGroupRef *KubernetesNameRef `json:"serverGroupRef,omitempty"`

	// differentHostServerRefs is a list of references to Server objects.
	// The server will be scheduled on a different host than all specified servers.
	// +listType=set
	// +kubebuilder:validation:MaxItems:=64
	// +optional
	// +orc:kustomize:ref=Server
	DifferentHostServerRefs []KubernetesNameRef `json:"differentHostServerRefs,omitempty"`

	// sameHostServerRefs is a list of references to Server objects.
	// The server will be scheduled on the same host as all specified servers.
	// +listType=set
	// +kubebuilder:validation:MaxItems:=64
	// +optional
	// +orc:kustomize:ref=Server
	SameHostServerRefs []KubernetesNameRef `json:"sameHostServerRefs,omitempty"`

	// query is a conditional statement that results in compute nodes
	// able to host the server.
	// +kubebuilder:validation:MaxLength:=1024
	// +optional
	Query string `json:"query,omitempty"`

	// targetCell is a cell name where the server will be placed.
	// +kubebuilder:validation:MaxLength:=255
	// +optional
	TargetCell string `json:"targetCell,omitempty"`

	// differentCell is a list of cell names where the server should not
	// be placed.
	// +listType=set
	// +kubebuilder:validation:MaxItems:=64
	// +kubebuilder:validation:items:MaxLength=1024
	// +optional
	DifferentCell []string `json:"differentCell,omitempty"`

	// buildNearHostIP specifies a subnet of compute nodes to host the server.
	// The host IP should be provided in an CIDR format like 10.10.10.10/24.
	// +optional
	BuildNearHostIP *CIDR `json:"buildNearHostIP,omitempty"`

	// additionalProperties is a map of arbitrary key/value pairs that are
	// not validated by Nova.
	// +optional
	AdditionalProperties map[string]string `json:"additionalProperties,omitempty"`
}

// +kubebuilder:validation:MaxProperties:=1
// +kubebuilder:validation:MinProperties:=1
type UserDataSpec struct {
	// secretRef is a reference to a Secret containing the user data for this server.
	// +optional
	// +orc:kustomize:ref=Secret
	SecretRef *KubernetesNameRef `json:"secretRef,omitempty"`
}

// ServerFilter defines an existing resource by its properties
// +kubebuilder:validation:MinProperties:=1
type ServerFilter struct {
	// name of the existing resource
	// +optional
	Name *OpenStackName `json:"name,omitempty"`

	// availabilityZone is the availability zone of the existing resource
	// +kubebuilder:validation:MaxLength=255
	// +optional
	AvailabilityZone string `json:"availabilityZone,omitempty"`

	FilterByServerTags `json:",inline"`
}

// ServerResourceStatus represents the observed state of the resource.
type ServerResourceStatus struct {
	// name is the human-readable name of the resource. Might not be unique.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Name string `json:"name,omitempty"`

	// hostID is the host where the server is located in the cloud.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	HostID string `json:"hostID,omitempty"`

	// status contains the current operational status of the server,
	// such as IN_PROGRESS or ACTIVE.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Status string `json:"status,omitempty"`

	// imageID indicates the OS image used to deploy the server.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	ImageID string `json:"imageID,omitempty"`

	// availabilityZone is the availability zone where the server is located.
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	AvailabilityZone string `json:"availabilityZone,omitempty"`

	// serverGroups is a slice of strings containing the UUIDs of the
	// server groups to which the server belongs. Currently this can
	// contain at most one entry.
	// +kubebuilder:validation:MaxItems:=32
	// +kubebuilder:validation:items:MaxLength=1024
	// +listType=atomic
	// +optional
	ServerGroups []string `json:"serverGroups,omitempty"`

	// volumes contains the volumes attached to the server.
	// +kubebuilder:validation:MaxItems:=64
	// +listType=atomic
	// +optional
	Volumes []ServerVolumeStatus `json:"volumes,omitempty"`

	// interfaces contains the list of interfaces attached to the server.
	// +kubebuilder:validation:MaxItems:=64
	// +listType=atomic
	// +optional
	Interfaces []ServerInterfaceStatus `json:"interfaces,omitempty"`

	// tags is the list of tags on the resource.
	// +kubebuilder:validation:MaxItems:=50
	// +kubebuilder:validation:items:MaxLength=1024
	// +listType=atomic
	// +optional
	Tags []string `json:"tags,omitempty"`

	// metadata is the list of metadata key-value pairs on the resource.
	// +kubebuilder:validation:MaxItems:=128
	// +listType=atomic
	// +optional
	Metadata []ServerMetadataStatus `json:"metadata,omitempty"`

	// configDrive indicates whether the server was booted with a config drive.
	// +optional
	ConfigDrive *bool `json:"configDrive,omitempty"`
}

// ServerMetadataStatus represents a key-value pair for server metadata in status.
type ServerMetadataStatus struct {
	// key is the metadata key.
	// +kubebuilder:validation:MaxLength:=255
	// +optional
	Key string `json:"key,omitempty"`

	// value is the metadata value.
	// +kubebuilder:validation:MaxLength:=255
	// +optional
	Value string `json:"value,omitempty"`
}
