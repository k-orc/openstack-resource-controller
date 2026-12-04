# Enhancement: Managed Server States

| Field | Value |
|-------|-------|
| **Status** | proposed |
| **Author(s)** | @winiciusallan |
| **Created** | 2026-12-02 |
| **Last Updated** | 2026-12-09 |
| **Tracking Issue** | [#1069](https://github.com/k-orc/openstack-resource-controller/issues/1069) |

## Summary

Right now ORC assumes a Server should always be running. Once Nova
builds the instance and it reaches `ACTIVE`, ORC has no way to change
its state. If you want to stop, shelve or suspend the VM, you have to
use the OpenStack CLI or Horizon.

This enhancement adds an optional `state` field to the Server spec.
Users set the state they want the instance to be in (`ACTIVE`,
`SHUTOFF`, `PAUSED`, `SUSPENDED` or `SHELVED`). The Server controller
compares it with what Nova reports and calls the server action that
gets it there (start, stop, pause, shelve and so on).

Nova treats an instance's state as a state machine, and not every
transition is allowed directly. A stopped server can't be paused, it
has to be started first. In the proposed change, users should only
have to say where they want the server to end up.

## Motivation

Changing an instance's state is one of the most common day-2
operations in any cloud. Some use cases:

- Stopping machines outside working hours to free capacity and cut
costs on clouds.
- Pausing or suspending a VM to freeze its workload without losing
what's in memory, while investigating an incident.

ORC users can't do any of this through the ORC API today. The only
option is to act on OpenStack directly.

The ORC controller marks a Server as `Available` only when Nova
reports `ACTIVE`. Anything else is treated as "not ready yet", so the
controller keeps polling the resource until its `ACTIVE` again. A
server that someone stopped on purpose looks the same as one that is
still building or stuck, and the object is only reconciled if an
external actor changes the Server state.

## Goals

- Let users declare the state a Server should be in, using the
existing Server API, without taking control of its state unless they
set the field.
- Let users declare only the target state. If Nova can't move the
server there in one step, the controller goes through the
intermediate states on its own, instead of rejecting the change or
making the user apply each step by hand.
- Make sure a server that is intentionally not `ACTIVE` reaches a
stable state in ORC.
- Keep the declared state when the server is changed outside ORC. If
someone stops a server that should be `ACTIVE`, ORC brings it back on
the next resync, the same way it does for other mutable fields.

## Non-Goals

- Recovering an instance from `ERROR`.
- One-off actions such as reboot, rebuild or live migration. These
aren't states, they're operations: once they finish, the server is
back where it started.
- Resizing. Resize goes through its own states and touches the flavor,
which is immutable today. It might be supported in the future, but
it's out of scope here.
- Controlling shelve offloading. Whether a shelved server stays on its
host or is offloaded depends on Nova's setting. ORC treats both as
`SHELVED` and won't offer a separate state for each.
- Adding a new Kind or controller. Server state belongs to the Server,
so it's managed by the existing Server CRD and controller.

## Proposal

The state is managed by the existing Server CRD and controller. No new
Kind is needed.

### API

We add a `state` field to `ServerResourceSpec`:

```go
// ServerState is the desired state of a server.
// +kubebuilder:validation:Enum:=ACTIVE;SHUTOFF;PAUSED;SUSPENDED;SHELVED
type ServerState string

const (
	ServerStateActive    ServerState = "ACTIVE"
	ServerStateStopped   ServerState = "SHUTOFF"
	ServerStatePaused    ServerState = "PAUSED"
	ServerStateSuspended ServerState = "SUSPENDED"
	ServerStateShelved   ServerState = "SHELVED"
)

type ServerResourceSpec struct {
	// state is the desired state of the server. If unset, ORC does not
	// manage the server's state.
	// +optional
	State ServerState `json:"state,omitempty"`

	...
}
```

The field is optional and mutable. When it is unset, ORC reports the
state Nova returns but does not try to change it. Removing the field
stops state management without undoing previous actions.

Here's how a user would stop a server:

```yaml
apiVersion: openstack.k-orc.cloud/v1alpha1
kind: Server
metadata:
  name: dev-box
spec:
  cloudCredentialsRef:
    cloudName: openstack
    secretName: openstack-clouds
  managementPolicy: managed
  resource:
    ...
    state: SHUTOFF
```

Both shelved statuses count as `SHELVED`. Whether Nova offloads a
shelved server is a deployment setting (`shelved_offload_time`), not
something the user picks per server.

Like the rest of `spec.resource`, the field only applies to managed
servers so an unmanaged or imported Server is never started or
stopped by ORC.

### State transitions

Nova only allows some transitions. This graph shows the ones this
enhancement uses. Each arrow is labelled with the server action that
performs it. More details are in the
[Nova VM states documentation](https://docs.openstack.org/nova/latest/reference/vm-states.html).

```mermaid
flowchart TD
    A[ACTIVE] -->|stop| B
    A -->|pause| C
    A -->|shelve| D
    A -->|suspend| E

    B[SHUTOFF] --> |start| A
    B --> |shelve| D

    C[PAUSED] --> |unpause| A
    C --> |shelve| D

    D[SHELVED] --> |unshelve| A

    E[SUSPENDED] --> |resume| A
    E --> |shelve| D
```

The important thing about this graph is that `ACTIVE` is connected to
everything. Every state can go back to `ACTIVE`, and `ACTIVE` can reach
every state. So there's always a path from any state to any other, even
when there's no direct edge. For example, `SHUTOFF` to `PAUSED` isn't
allowed by Nova, but `SHUTOFF` to `ACTIVE` to `PAUSED` is.

Because of that, ORC doesn't reject spec changes based on the previous
value. The user only declares where the server should end up. On each
reconcile, the controller looks at the current state in Nova and
performs the next step towards the desired one. This is the full table
of "next action", with the current state as rows and the desired state
as columns:

| current \ desired | ACTIVE   | SHUTOFF  | PAUSED   | SUSPENDED | SHELVED |
|-------------------|----------|----------|----------|-----------|---------|
| **ACTIVE**        | -        | stop     | pause    | suspend   | shelve  |
| **SHUTOFF**       | start    | -        | start    | start     | shelve  |
| **PAUSED**        | unpause  | unpause  | -        | unpause   | shelve  |
| **SUSPENDED**     | resume   | resume   | resume   | -         | shelve  |
| **SHELVED**       | unshelve | unshelve | unshelve | unshelve  | -       |

A path never has more than two steps, and the second one always starts
from `ACTIVE`.

Going through `ACTIVE` really boots the guest. For example, moving from
`SHELVED` to `SHUTOFF` unshelves the server, which starts it, and then
stops it again. Users should know this, because the workload inside the
VM will run for a short time. This must be documented very clearly.

### Controller changes

#### A new `reconcileState` reconciler

State is changed through server actions, not the server Update API.
That makes it a single-concern reconciler, following the naming
convention used by the other controllers. A rough sketch:

```go
func (actuator serverActuator) reconcileState(ctx context.Context, obj orcObjectPT, osResource *osResourceT) progress.ReconcileStatus {
	desired := obj.Spec.Resource.State
    // If not explicitly defined, we don't try to reconcile the state.
	if desired == "" {
		return nil
	}

	// Nova is still processing a previous action (e.g. task_state is
	// "powering-off"). Sending another action now would fail, so we
	// wait for it to finish.
	if osResource.TaskState != "" {
		return progress.WaitingOnOpenStack(progress.WaitingOnReady, serverActivePollingPeriod)
	}

	current, ok := serverStateFromStatus(osResource.Status)
	if !ok {
		// BUILD, ERROR, etc. These are handled by checkStatus.
		return nil
	}
	if current == desired {
		return nil
	}

	action := nextAction[current][desired]
	if err := action(ctx, actuator.osClient, osResource.ID); err != nil {
		// See "Error handling" below
		return progress.WrapError(err)
	}

	// The action is asynchronous: poll until Nova reports the new state,
	// then the next reconcile performs the following step, if any.
	return progress.WaitingOnOpenStack(progress.WaitingOnReady, serverActivePollingPeriod)
}
```

The controller does one action per reconcile and checks Nova again
before the next one. It never decides based on the previous spec value
or on what it did last time. That way, when Nova reports a state that
ORC didn't cause (someone used Horizon, or a host failure stopped the
VM), ORC handles it the same as any other difference between spec and
reality. With drift detection enabled, ORC fixes it on the next resync.

#### Changes to status reconcilers

Today, `checkStatus` and `ResourceAvailableStatus` both treat any
status other than `ACTIVE` as "still waiting" and poll every 15
seconds. With this enhancement, a different state like `SHUTOFF` might
be what the user asked for. When `state` is set, compare against that
value. When it is unset, keep the existing availability check.

This affects other objects that depend on a Server being available,
such as a Port with `hostID.serverRef`.

Add `status.resource.taskState`. It makes it clear why a server is
still `Progressing` (showing that an instance is being shut off, for
example).


## Risks and Edge Cases

### Error handling

Server actions fail for different reasons, and they need different
handling:

- Nova returns 409 when an action isn't allowed in the
current state (e.g. someone else started a task right before ORC).
Normally ORC treats 409 as a terminal error, but here it's usually a
race. The controller should requeue and recompute the next action from
the fresh state.
- Not every hypervisor supports pause or suspend, and cloud policy
might forbid some actions. Retrying won't help, so these should be
terminal errors with a clear message. The exact error codes still need
to be checked against Nova.
- For transient failures (5xx, timeouts) use the default backoff.

### Interaction with other reconcilers

The generic reconciler runs every reconciler from
`GetResourceReconcilers` on each reconcile, even if an earlier one
asked to wait. So `reconcileTags`, `reconcileMetadata`,
`reconcilePortAttachments` and `reconcileVolumeAttachments` will also
run while the server is stopped, shelved or between states. We still
need to check what Nova allows in each state. Any reconciler that
can't run in a given state should wait instead of failing.

The controller shouldn't wait for the Server to be `ACTIVE` when an
operation is not really needed (e.g. port or volume attachment).

### Creating a server in a non-ACTIVE state

Nova's create API doesn't accept an initial state, so a Server created
with `state: SHUTOFF` is built normally. Once it reaches `ACTIVE`,
`reconcileState` moves it to the desired state, the same way as for an
existing server.

## Alternatives Considered

### Rejecting invalid transitions with CEL validation

Since Nova only allows some transitions, one option is to make the API
server reject the spec changes Nova wouldn't accept. Kubernetes
supports this with CEL transition rules, which compare the new value
(`self`) with the old one (`oldSelf`). ORC already uses the simplest
form of this, `self == oldSelf`, to make fields like `imageRef` and
`flavorRef` immutable.

For `state`, the rule would encode the graph from the Proposal as a
map from each state to the states it can move to directly:

```go
// +kubebuilder:validation:Enum:=ACTIVE;SHUTOFF;PAUSED;SUSPENDED;SHELVED
// +kubebuilder:validation:XValidation:rule="self == oldSelf || self in {'ACTIVE': ['SHUTOFF','PAUSED','SUSPENDED','SHELVED'], 'SHUTOFF': ['ACTIVE','SHELVED'], 'PAUSED': ['ACTIVE','SHELVED'], 'SUSPENDED': ['ACTIVE','SHELVED'], 'SHELVED': ['ACTIVE']}[oldSelf]",message="invalid state transition"
// +optional
State ServerState `json:"state,omitempty"`
```

The graph is simple enough that the same rule can be written in a
shorter way. Any move from `ACTIVE` is allowed, any state can go back
to `ACTIVE`, and any state can be shelved:

```
self == oldSelf || oldSelf == 'ACTIVE' || self in ['ACTIVE', 'SHELVED']
```

The enum matters here too. Without it, a value that isn't a key of the
map would make the lookup `{...}[oldSelf]` fail with an error instead
of a clear validation message.

The nice part of this approach is the feedback. A user who changes
`SHUTOFF` to `PAUSED` gets an error from `kubectl apply` right away,
instead of finding out later from the object's conditions.

## Implementation History

- 2026-12-09: Enhancement proposed
