# ORC upgrade preflight

`orc-preflight` checks OpenStack settings affected by an ORC upgrade. It
compares the stored specs with live OpenStack values and suggests spec edits to
preserve those values. It does not write to Kubernetes, OpenStack, or manifest
files.

## Supported upgrades

| From | To | Settings checked |
|------|----|------------------|
| `v2.6.0` | `v3.0.0-pre1` | Flavor extra specs and Router static routes |

The command reports **Blocked** for an unsupported version pair.

## Run before upgrading

Build the command from source and point it at the cluster you plan to upgrade:

```sh
go build -o bin/orc-preflight ./cmd/preflight
bin/orc-preflight --context my-cluster --from v2.6.0 --to v3.0.0-pre1
```

The command needs permission to list the affected ORC kinds across all
namespaces and read the Secrets they reference. It reads OpenStack with each
object's cloud credentials. If the controller uses a custom default CA, pass
its CA bundle with `--default-ca-certs`.

| Exit code | Verdict | What to do |
|-----------|---------|------------|
| `0` | Ready | No migration action is needed for the settings checked. |
| `1` | Action required | Review the suggested spec edits before upgrading. |
| `2` | Blocked | Resolve the reported issues before starting the new controller. Invocation errors also exit `2`. |

For each finding, the YAML report identifies the object and field. When the
stored and live values differ and the live value fits the new CRD, the report
includes a suggested `spec.resource` fragment for the source manifest. A
missing `status.id` or a field missing from the OpenStack response blocks the
check. An empty list or map returned by OpenStack is a value the check can use.

Stop the controller and install the new CRDs before applying the reviewed
spec edits. Check that Kubernetes accepts the edits on the existing objects,
then rerun preflight with the same version pair. Start the new controller only
when preflight reports **Ready**. That verdict covers only the settings checked
at the time of the scan.

## Add a migration check

Follow the [upgrade-impact review](../../enhancements/managed-settings-upgrades.md#review-changes-for-upgrade-impact)
to decide whether the change needs a check. To add one:

1. Register the check for the affected version pairs in the `migrations`
   table in [`preflight.go`](preflight.go).
2. Read the stored spec and the live OpenStack value. Compare them the way the
   target controller does. Return an error if the live value cannot be read.
3. Check that the live value fits the target CRD before suggesting a spec
   edit. For example, Router routes are keyed by destination, so the Router
   check blocks if two live routes have the same destination.
4. Test all three verdicts and add an upgrade test as described in the
   [release gate](../../enhancements/managed-settings-upgrades.md#release-gate).

The Flavor and Router checks in [`v3pre1.go`](v3pre1.go) use the shared list
helper for inventory, credential lookup, and reporting. Use that helper when
the controller reconciles the whole list and a missing field means an empty
list. A check for an immutable field or a change to recreation behavior must
account for when the controller uses the field and how an operator can stage
the value on an existing object.

Run the command tests with `go test ./cmd/preflight`.
