# Enhancement: Preserve OpenStack settings during upgrades

| Field | Value |
|-------|-------|
| **Status** | Draft for review |
| **Author(s)** | TBD |
| **Created** | 2026-12-07 |
| **Last Updated** | 2026-12-08 |
| **Tracking Issue** | TBD |

## Summary

In any release, a new spec field can make ORC authoritative for an OpenStack
setting previously managed outside ORC. If the existing spec leads the new
controller to expect a different value or no value at all, it can overwrite or
remove the live setting even when the manifest is valid and unchanged.

Before upgrading, operators can run a read-only check to see which settings
ORC would change. The tool suggests spec edits that operators can review and
apply before starting the new controller.

## Motivation

An additive CRD change can keep existing objects valid and still change what
the controller does to an existing OpenStack resource. This is separate from the
schema compatibility covered by [API Compatibility for ORC v3](api-versioning.md).

For example, `v3.0.0-pre1` added management of Flavor extra specs and Router
static routes. For these fields, the new controller treats omission or an empty
list as a request for no entries, so it can remove values set outside ORC on
its first reconcile.

## Goals

- Keep the spec authoritative for settings ORC exposes on managed resources.
- Review new fields for upgrade risks and give operators a way to find and
  stage changes that preserve existing settings.

## Non-Goals

- Letting operators turn ORC management on or off for individual settings, or
  manage the same setting through both ORC and another OpenStack client.
- Making all fields behave the same way when left out. Depending on the field,
  leaving it out can clear the setting, use a default, or leave it unchanged.
- Automatic adoption, a new API version, or changes to unmanaged resources or
  unrelated field behavior.

## Proposal

### Review changes for upgrade impact

Require an upgrade-impact decision before merging any PR that changes a
managed spec field or how ORC applies it to OpenStack. This includes
controller-only changes, even when the CRD is unchanged. CI checks that the
decision is recorded; reviewers decide whether a migration check is needed.

For an unchanged object from a supported source release, ask:

1. **Will Kubernetes still accept the existing spec with the new CRDs?** Use
   `make verify-crd-compat` to flag schema changes such as new required fields,
   changed defaults, or new validation rules. If preserving a live value
   requires a spec edit, test that edit on an existing object with the new
   CRDs. A spec can be valid as is while a rule prevents adding a field to it.
2. **What does the target do to the existing resource?** Check which
   post-create operations run in its current state, including setup and work on
   related resources. Compare the effect of an omitted, empty, or populated
   field with the live value. Skip this check for create-only fields.
3. **What changes if ORC recreates the resource?** Compare source and target
   behavior for the same spec, even if the existing resource is unaffected.
   If behavior changes, check whether the target preserves the live value.
   Report pre-existing mismatches separately from upgrade regressions.

Record **No migration check needed** if validation and relevant behavior are
unchanged, or **Migration check required** if either changes. If a check is
required, record the affected resources and releases, including the first
affected release. Describe how to read and compare values and whether and how
they can be staged. Add a preflight check and a CI upgrade test for that
scenario. Treat a possible overwrite or removal as a behavioral break even if
the schema is additive. Field semantics are the same for new and upgraded
objects.

For example, [`Port.spec.resource.valueSpecs`](../api/v1alpha1/port_types.go#L253)
is immutable and [used at creation](../internal/controllers/port/actuator.go#L238).
On recreation, ORC does not send values absent from the spec. The standard
[`+orc:immutableOnCreate` rule](../website/docs/development/coding-standards.md#immutable-fields)
prevents adding an omitted, optional field without a default to an existing
spec. A schema default freezes the effective value instead of copying the live
one. Stopping the controller does not bypass API validation. If an older spec
needs a value, including for a new required immutable field, provide a tested
way to initialize it once without permitting later changes or removal. If the
value cannot be staged, block the upgrade.

### Run the read-only preflight

Run the preflight tool from the new release and pass the old and new ORC
versions. The tool runs only the migration checks that apply to that upgrade.

For each affected object, compare what the new controller would do with the
live OpenStack setting. Check the live value even if the existing spec would
fail validation. Suggest an edit only if it preserves the live values and
resolves any validation issues, and there is a tested way to apply it with the
new CRDs. If the edit needs an ORC reference, find a ready object in the same
namespace with the same OpenStack cloud and ID.

- **Blocked:** The version pair is unsupported, the inventory is incomplete,
  a read fails, an effect is unknown, or a needed value cannot be staged. This
  includes missing or ambiguous references. Never suggest an empty list after a
  failed lookup.
- **Action required:** No blockers, but at least one spec change needs staging.
  Propose `spec.resource` fragments for review.
- **Ready:** All applicable checks pass, or the supported version pair has no
  applicable checks. Only this verdict returns a successful exit status and
  allows the rollout to proceed. It covers the reviewed migrations at the time
  of the scan, not unrelated risks or subsequent changes.

Explain each blocker. Report object findings by kind, namespace, name, and
field, with the observed value, expected effect, and proposed change when
known. Do not write to Kubernetes, OpenStack, or manifest files.

### Stage the specs before rollout

Publish the CRDs and controller manifests separately so operators can upgrade
the CRDs without deploying the new controller.

1. Run preflight before installing the new CRDs. Resolve blockers and put
   reviewed values in the source manifests. Do not omit a field to bypass a
   blocker.
2. Pause automated rollouts and conflicting manifest syncs, stop the controller,
   and apply only the new CRDs.
3. With the new CRDs installed, check that Kubernetes accepts the exact edits
   to the existing objects, then apply the reviewed manifests. Running preflight
   with the old CRDs does not prove those edits will be accepted.
4. Rerun preflight against the stored specs and current OpenStack values. Only
   proceed on **Ready**.
5. Deploy the new controller. Resume automation once the source manifests
   reflect the staged specs.

Document this order in the upgrade guide, installation page, and changelog.

### Release gate

Test each migration in CI using the
[Kind and DevStack E2E setup](../.github/workflows/e2e.yaml). Start with an
affected source release and a managed resource with a live setting to
preserve. If the source release does not manage that setting, set it directly
in OpenStack. When preflight suggests an edit, stage it and rerun the check.
Start the new controller only if preflight reports **Ready**.

Before shipping a behavioral break, verify:

- [ ] The CRDs can be upgraded on their own. Applying them leaves the
  controller stopped.
- [ ] The revised spec is stored before the target starts. Its first reconcile
  preserves the live value without removing and re-adding it. Intentional
  clearing works afterward, including omission or an empty list where relevant.
- [ ] Preflight runs each check only on the upgrade paths that need it and
  makes no writes. A staged value returns **Ready**. A missing but stageable
  value returns **Action required**. Unrepresentable values, unresolved
  references, and failed OpenStack reads return **Blocked** without suggesting
  an empty list.
- [ ] If an immutable field needs migration, an existing object can initialize
  it, later updates and removal are rejected, and recreation uses the staged
  value. Without a supported migration, preflight reports a blocker instead
  of proposing an invalid update.

## Risks and Edge Cases

- **Incomplete inventory:** Use credentials that can enumerate affected
  resources and read their settings. Block if the inventory cannot be verified.
- **Concurrent writes:** Avoid changing the affected OpenStack settings between
  inventory and rollout. Keep automation paused while staging the specs.
- **Rollback:** Restarting the old controller does not restore removed values.
  Keep the inventory for recovery and compare it with live state after reconcile.

## Alternatives Considered

- **Release notes only:** Warns operators but provides no safe point to stage specs.
- **Per-field opt-in or omission means unmanaged:** Preserves values at the cost
  of making ownership depend on field state.
- **Serve a new API version for behavior changes:** Keep older versions and
  their behavior so existing manifests still work. Convert all versions to a
  common controller model. The open question is how one CRD storage version
  would preserve each version's fields and rules, such as whether omission
  means "leave unchanged" or "clear", even when older clients update objects.
  ORC would have to maintain and test those conversions indefinitely.
- **Manual inventory only:** Keep it as a fallback; operators should not have to
  discover affected objects and map IDs by hand for each migration.
- **Auto-apply suggestions:** Cannot distinguish intentional clears from values
  to preserve, and leaves source manifests unchanged.

## Implementation History

- 2026-12-07: Drafted for review.
