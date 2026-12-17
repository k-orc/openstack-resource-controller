# Upgrading

This page covers changes that need attention when upgrading between ORC
versions. For the steps to update the controller and CRDs, see the
[upgrade instructions for your installation method](../installation.md#upgrading).

## From v2 to v3

Review these backward-incompatible changes before upgrading from ORC v2 to
v3. For the full list of changes, see the
[changelog](../changelog.md#v30-pre1-october-14-2026).

### Flavor extra specs and Router static routes

Starting in `v3.0.0-pre1`, ORC reconciles `spec.resource.extraSpecs` on managed
Flavors and `spec.resource.routes` on managed Routers. The new controller can
remove live OpenStack entries that are not listed in the spec. An omitted or
empty list means no entries, even if the existing manifest is still valid.

Before upgrading, check the live extra specs and routes in OpenStack. If you
need to preserve any values, stage them in the ORC specs before the new
controller starts. If you do not have a tested way to stage those changes
with your installation method, defer the upgrade.

### Go module path

The module path changed from `github.com/k-orc/openstack-resource-controller/v2`
to `github.com/k-orc/openstack-resource-controller/v3`. Update all Go imports:

```bash
find . -name '*.go' -exec sed -i \
  's|k-orc/openstack-resource-controller/v2|k-orc/openstack-resource-controller/v3|g' {} +
```

### Server: imageRef

`imageRef` changed from a required value field (`KubernetesNameRef`) to an
optional pointer (`*KubernetesNameRef`). A new CEL rule requires exactly one of
`imageRef` or `bootVolume` to be set.

No YAML changes are required if `imageRef` is already set. Go code referencing
this field must handle the pointer (e.g. using `ptr.Deref`).

### Server: serverGroupRef

The field `spec.resource.serverGroupRef` is deprecated in favor of
`spec.resource.schedulerHints.serverGroupRef`. Manifests written for v2 keep
working without changes. The two fields are mutually exclusive; new manifests
should use `schedulerHints`.

```yaml
# Deprecated (v2)
spec:
  resource:
    serverGroupRef: my-server-group

# Preferred (v3)
spec:
  resource:
    schedulerHints:
      serverGroupRef: my-server-group
```

You can move an existing Server to the new field by applying its updated
manifest, as long as the Server does not already have `schedulerHints`.
`schedulerHints` is immutable once set, so a Server that has other scheduler
hints must keep using the deprecated field.

v3.0-pre1 removed the top-level field without deprecating it. If you upgraded
from v2 to v3.0-pre1, the API server dropped the field from any Server that was
written while the v3.0-pre1 CRDs were installed, including by the controller
updating its status. Existing OpenStack servers keep their server group, but
ORC no longer uses it if it has to re-create the server. After upgrading,
re-apply your Server manifests with the deprecated `spec.resource.serverGroupRef`
to restore the missing reference. You can then move the reference to
`schedulerHints.serverGroupRef` if the Server has no existing `schedulerHints`.

### Network: provider to segments

The single `status.resource.provider` object has been replaced by a
`status.resource.segments` list that can represent multi-segment provider
networks. Any code or tooling reading `status.resource.provider` must switch to
`status.resource.segments`.

```yaml
# Before (v2)
status:
  resource:
    provider:
      networkType: vlan
      physicalNetwork: provider-net
      segmentationID: 100

# After (v3)
status:
  resource:
    segments:
      - networkType: vlan
        physicalNetwork: provider-net
        segmentationID: 100
```

A new `spec.resource.segments` field allows setting provider segments at
creation time.

### Port: securityGroupRefs

The Go type of `securityGroupRefs` changed from `[]OpenStackName` to
`[]KubernetesNameRef`. The YAML representation is identical (a list of
strings), so no manifest changes are needed. The values were always intended to
be ORC SecurityGroup object names. The maximum length of each item changed from
255 to 253 characters, the maximum length of a Kubernetes object name.

Go code that references this field type must be updated accordingly.

### Status bool fields (Go code only)

Five status fields changed from bare `bool` to `*bool` so that `false` is
distinguishable from unset in JSON:

- `ApplicationCredentialResourceStatus.Unrestricted`
- `ImageResourceStatus.Protected`
- `SecurityGroupResourceStatus.Stateful`
- `ServerResourceStatus.ConfigDrive`
- `UserResourceStatus.Enabled`

Existing YAML manifests are not affected since these are status-only fields.

```go
// Before (v2)
if status.Resource.Protected {

// After (v3)
if ptr.Deref(status.Resource.Protected, false) {
```
