# Coding Standards

This page documents the coding standards and patterns used throughout ORC.

## Copyright headers

Every source file must carry the Apache 2.0 copyright header from
`hack/boilerplate.go.txt`. Do **not** include a year in the copyright line.

## Package structure

Each controller lives in its own package under `internal/controllers/<resource>/`:

| File | Purpose |
|------|---------|
| `controller.go` | Controller setup, name, and `SetupWithManager` |
| `actuator.go` | OpenStack CRUD operations |
| `status.go` | Status writer implementation |
| `zz_generated.*.go` | Generated code (do not edit) |

Package-scoped variables for the controller name, finalizers, and dependencies are defined in `controller.go` or `zz_generated.controller.go`.

## Type aliases

Use type aliases at the top of `actuator.go` to improve readability:

```go
// OpenStack resource types
type (
    osResourceT = flavors.Flavor

    createResourceActuator = generic.CreateResourceActuator[orcObjectPT, orcObjectT, filterT, osResourceT]
    deleteResourceActuator = generic.DeleteResourceActuator[orcObjectPT, orcObjectT, osResourceT]
    helperFactory          = generic.ResourceHelperFactory[orcObjectPT, orcObjectT, resourceSpecT, filterT, osResourceT]
)
```

## Interface compliance

Use compile-time interface assertions to verify actuators implement required interfaces:

```go
var _ createResourceActuator = flavorActuator{}
var _ deleteResourceActuator = flavorActuator{}
```

## Error handling

For detailed information on error handling patterns, including transient vs terminal errors and `ReconcileStatus`, see [Controller Implementation](controller-implementation.md#transient-and-terminal-errors).

## Resource reconcilers

Each resource reconciler returned by `GetResourceReconcilers` must target exactly one OpenStack API. Operations that use a separate API from the resource's Update API (e.g. Neutron tags, security group rules, flavor extra specs) must be implemented as their own reconciler, not embedded in `updateResource`. See [ReconcileResourceActuator](interfaces.md#reconcileresourceactuator) for details.

## API compatibility

ORC serves a single API version, `v1alpha1`, and users upgrade objects in
place. Spec changes in a served API version must not break existing
manifests or stored objects:

- Add fields; do not remove or rename them. To replace a field, keep the old
  one as a deprecated alias that the controller still reads, and use a CEL
  rule to make the two mutually exclusive.
- Only loosen validation: do not add required fields, lower maximums, raise
  minimums, add or change patterns, or remove enum values. Kubernetes
  validation ratcheting accepts unchanged invalid values on update, but new
  objects are still rejected.
- A new CEL rule must hold for every object that was valid before the change.

Status fields are not covered by this policy. Breaking spec changes require a
new API version.

`make verify-crd-compat` compares the CRDs against the latest release, or
against `CRD_COMPAT_BASE` if set, using
[crdify](https://github.com/kubernetes-sigs/crdify). CI runs the same check
against the base of each pull request. It reports every CEL rule change, so
when a change is intentional and safe (for example a status field removal, or
a CEL rule that cannot reject existing objects), add the `crd-compat-override`
label and explain why in the pull request description.

## Immutable fields

Use `+orc:immutableOnCreate` to freeze a field when a managed resource is
created, regardless of whether the field is optional or required:

```go
// +orc:immutableOnCreate
AvailabilityZone string `json:"availabilityZone,omitempty"`
```

`make manifests` emits the same parent-scoped CEL transition rule for all
fields marked this way. It freezes presence and value as seen by validation:

- An optional field without a default cannot be added, removed, or changed.
- A required field cannot be changed; the schema already requires its presence.
- A defaulted field cannot change its effective value. Omission is equivalent
  to supplying the schema default explicitly.

The marker supports non-nullable fields directly on a resource spec. Removing
an optional ancestor could otherwise skip the rule. A managed object cannot
omit `spec.resource` or change its management policy.

Use explicit CEL for exceptions such as one-way transitions or alias migrations.
The shared suite in `test/apivalidations/immutability_test.go` covers the
standard marker behavior. Add resource-specific tests for interactions such
as defaulting, mutually exclusive fields, or custom transitions.

## Logging

ORC uses four logging levels defined in `internal/logging/levels.go`:

### Status level

Always shown. Reserved for operational logs about the service itself:

- Startup and shutdown messages
- Runtime conditions indicating service state

```go
log.V(logging.Status).Info("Failed to reach API server")
```

### Info level

Default for most deployments. Log principal actions:

- Resource creation and deletion
- Reconcile completion (Progressing=False)

```go
log.V(logging.Info).Info("OpenStack resource created", "id", resource.ID)
```

### Verbose level

Additional context for administrators. Logs on every reconcile:

```go
log.V(logging.Verbose).Info("web-download is not supported", "reason", reason)
```

### Debug level

Very verbose, for development and debugging:

```go
log.V(logging.Debug).Info("Got resource", "resource", resource)
```

## Import ordering

Organize imports in three groups, separated by blank lines:

1. Standard library
2. Third-party packages
3. Internal packages

```go
import (
    "context"
    "errors"

    "github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
    ctrl "sigs.k8s.io/controller-runtime"

    orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
    "github.com/k-orc/openstack-resource-controller/v3/internal/controllers/generic/interfaces"
)
```

## RBAC markers

Define RBAC requirements using kubebuilder markers in `controller.go`:

```go
// +kubebuilder:rbac:groups=openstack.k-orc.cloud,resources=flavors,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=openstack.k-orc.cloud,resources=flavors/status,verbs=get;update;patch
```

## Pointer handling

Use `k8s.io/utils/ptr` for pointer operations:

```go
import "k8s.io/utils/ptr"

// Dereference with default
value := ptr.Deref(optionalField, defaultValue)

// Create pointer to value
ptr.To(someValue)
```

## Testing

### Test file naming

- Unit tests: `*_test.go` alongside source files
- API validation tests: `test/apivalidations/<resource>_test.go`
- CRD upgrade tests from published releases: `test/upgrade/<resource>_test.go`

### Mocking

Use generated mocks from `internal/osclients/mock/` for unit tests. Mocks are generated via `//go:generate` directives.

## Generated code

Files matching these patterns are generated and should not be edited:

- `zz_generated.*.go`
- Files in `pkg/clients/`

Always run `make generate` after modifying API types.
