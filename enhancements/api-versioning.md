# Enhancement: API Compatibility for ORC v3

| Field | Value |
|-------|-------|
| **Status** | implementable |
| **Author(s)** | mandre |
| **Created** | 2026-11-30 |
| **Last Updated** | 2026-11-30 |
| **Tracking Issue** | TBD |

## Summary

ORC v3.0.0-pre1 removed Server `spec.resource.serverGroupRef` from the
`openstack.k-orc.cloud/v1alpha1` API, which v2.6.0 also serves. Restore it in
`v1alpha1` as a permanent deprecated alias of
`spec.resource.schedulerHints.serverGroupRef`, so that both v2.6.0 and pre1
manifests are valid in v3.0.0. Do not introduce a new API version or a
conversion webhook. Adopt a policy, enforced in CI, that spec changes to a
served API version are additive or loosen validation.

## Motivation

The API version is the contract that tells clients which shape to expect.
v2.6.0 and pre1 both serve `v1alpha1`, but a v2.6.0 Server manifest that sets
`serverGroupRef` is not valid against the pre1 CRD:

- With strict field validation (the `kubectl` default), the API server rejects
  it.
- With lenient clients, the API server prunes the unknown field. The Server is
  created without its server group, so a placement policy such as
  anti-affinity is silently lost.

Existing OpenStack servers keep their server group, because ORC only uses it
at creation. The harm is to new Servers and to Servers that drift detection
re-creates.

### Scope of the break

A schema comparison of every CRD that existed in v2.6.0 against pre1 and
`main` found one spec field removal, Server `serverGroupRef`. The other changes
do not break valid v2.6.0 objects:

| Change | Assessment |
|---|---|
| Server `serverGroupRef` moved under `schedulerHints` | Breaking. Addressed by this proposal. |
| Port `securityGroupRefs` items: max length 255 to 253, pattern `^[^,]+$` removed | Values longer than 253 characters can never match a Kubernetes object name, and v2.6.0 already resolved these values as ORC SecurityGroup references. No change. |
| Domain and Flavor `spec.import.id`: `format: uuid` replaced by a pattern | The pattern accepts every UUID. Loosening. |
| Flavor and RouterInterface: whole-spec `self == oldSelf` replaced by per-field rules | Loosening. |
| Server: `imageRef` optional, CEL rule requiring `imageRef` or `bootVolume` | Every v2.6.0 Server has `imageRef`. Loosening. |
| Network `status.resource.provider` removed, five status `bool` fields became `*bool` | Status only. Not covered by the compatibility contract. |
| Changes between pre1 and `main` | Additive or loosening. |

## Goals

- Accept valid v2.6.0 Server manifests in v3.0.0 without edits.
- Keep accepting pre1 Server manifests, which use
  `schedulerHints.serverGroupRef`.
- Upgrade objects in place, keeping UIDs, finalizers, management policies,
  `status.id` and other operational state.
- Prevent future incompatible spec changes in a served API version from going
  unnoticed.

## Non-Goals

- A new API version (`v1alpha2`, `v1beta1`) in v3.0.0.
- Compatibility of observed status. Readers of Network
  `status.resource.provider` must use `status.resource.segments`.
- Reverting Go API changes. They are covered by the `/v3` module path.
- Restoring the Port `securityGroupRefs` item length limit to 255.

## Proposal

### Deprecated alias

Restore `spec.resource.serverGroupRef` in `ServerResourceSpec`:

- Mark it deprecated in favor of `schedulerHints.serverGroupRef`.
- Keep its v2.6.0 `self == oldSelf` immutability rule.
- Add a CEL rule on `ServerResourceSpec` that makes the two fields mutually
  exclusive.
- The controller reads whichever field is set, both to resolve the server
  group ID at creation and to index the ServerGroup dependency, so that a
  Server waiting on a ServerGroup is reconciled when it becomes available.

The alias stays in `v1alpha1` for as long as `v1alpha1` is served. It can be
dropped when ORC introduces a new API version for other reasons, at which
point a conversion webhook is justified anyway. Kubernetes uses the same
approach for Pod `spec.serviceAccount` and `spec.serviceAccountName`.

### Moving between spellings

Kubernetes does not evaluate transition rules when an optional field is set
or unset. A Server can therefore move from the top-level field to
`schedulerHints.serverGroupRef` with a plain apply, without a migration
procedure, as long as `schedulerHints` was absent. `schedulerHints` is itself
immutable, so a Server that already has other scheduler hints must keep the
deprecated field. The same rules already allowed setting or unsetting an
optional field in v2.6.0 and pre1, so this does not loosen immutability.

### Compatibility policy

Spec changes to a served API version must add fields or loosen validation.
To replace a field, keep the old one as a deprecated alias. A new CEL rule
must hold for every object that was valid before the change. Status fields are
not covered. Breaking spec changes require a new API version.

`make verify-crd-compat` runs
[crdify](https://github.com/kubernetes-sigs/crdify) on every CRD against the
latest release tag, or a given ref. CI runs it against the base of each pull
request that touches the CRDs. crdify reports every CEL rule change as
"unhandled", so reviewers can accept an intentional change with the
`crd-compat-override` label. Run against v2.6.0 and pre1, the check reports the
`serverGroupRef` removal.

The policy is documented in the development coding standards.

## Risks and Edge Cases

- **Servers written under the pre1 CRD:** The API server prunes unknown fields
  when it decodes objects from storage, not only on writes
  (`customresource_handler.go` in `k8s.io/apiextensions-apiserver`). Under the
  pre1 CRD, a stored top-level `serverGroupRef` is hidden. It is lost on the
  next write to the object, including a status update by the controller, and
  reappears on objects that were not written. Users who upgraded from v2.6.0
  to pre1 must re-apply their Server manifests, using either spelling. The
  upgrade guide and changelog say so.
- **Both spellings in one manifest:** Rejected by the mutual exclusion rule,
  even when the values are equal. Accepting equal values would only help
  clients that write both spellings, and no published release does.
- **Go clients:** Code that reads `schedulerHints.serverGroupRef` directly
  misses references set through the deprecated field. The Go `Deprecated:`
  marker points readers to the replacement.
- **Downgrade to pre1:** Reinstalling the pre1 CRDs hides the top-level field
  again, with the same effect as the original upgrade. Not supported.

## Release Gates

Before v3.0.0:

- API validation tests (`test/apivalidations/server_test.go`) cover each
  spelling on its own, both together, immutability of the deprecated field,
  the move to `schedulerHints`, and the rejected move into existing
  `schedulerHints`.
- Upgrade tests (`test/upgrade/server_test.go`) install the v2.6.0 Server CRD,
  create Servers as v2.6.0 would, install the current CRD, and check UID,
  finalizers, management policy, `status.id` and the server group reference.
  They also check that the v2.6.0 manifest re-applies with strict server-side
  apply, and cover an upgrade through pre1.
- The KUTTL test `server-deprecated-servergroupref` creates a Server with the
  deprecated field against OpenStack and checks server group membership.
- v3.0.0-pre2 ships with the fix and corrected release notes.

## Alternatives Considered

### Do nothing and document the break

v1alpha1 is an alpha API, so a break is permitted in principle. Rejected
because the failure mode for lenient clients is silent loss of placement
policy, and the fix is small.

### Restore the top-level field only

Make `spec.resource.serverGroupRef` canonical again and remove
`schedulerHints.serverGroupRef`. This breaks pre1 users a second time, after
they were told to migrate, needs a staged schema change to move live
references, and discards the nested layout, which groups placement hints
better.

### Serve `v1alpha2` with a conversion webhook

Keep the top-level field in `v1alpha1` and the nested field in `v1alpha2`, with
a CRD conversion webhook between them. Optionally keep both aliases in
`v1alpha1` during a transition and protect fields that old clients omit on
update. ORC has no webhook infrastructure: this would add certificate
management, Helm and OLM wiring, API server trust, and a new failure mode when
the webhook is unavailable. Pre1 users would still have to edit `apiVersion`
in their manifests. The cost is out of proportion to a single field rename.

## Implementation History

- 2026-11-30: Enhancement proposed

## References

- [Kubernetes CRD validation, pruning and transition rules](https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/)
- [Kubernetes CRD versioning](https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definition-versioning/)
- [Kubernetes API change guidance](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api_changes.md)
- [crdify](https://github.com/kubernetes-sigs/crdify)
