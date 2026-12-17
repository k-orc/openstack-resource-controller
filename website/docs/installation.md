# Installation

Use `kubectl` to install ORC from a release manifest without additional
tooling. Choose Helm if you manage deployments with charts, or OperatorHub
(OLM) if you want OLM to manage upgrades.

## Prerequisites

- Kubernetes v1.29 or later (required for CEL validations)
- `kubectl` configured for the target cluster
- Cluster administrator access to set up the controller and its cluster-scoped
  resources

## Install

=== "kubectl"

    Apply the manifest from the latest stable GitHub release:

    ```bash
    kubectl apply --server-side -f \
      https://github.com/k-orc/openstack-resource-controller/releases/latest/download/install.yaml
    ```

    The manifest includes the Custom Resource Definitions (CRDs), the
    `orc-system` namespace, the controller Deployment, and its RBAC. Record the
    release tag you installed so you can use the same manifest if you uninstall.

    To install a specific version, including a prerelease, choose a tag from
    the [GitHub releases page](https://github.com/k-orc/openstack-resource-controller/releases):

    ```bash
    ORC_VERSION='vX.Y.Z' # Replace with a GitHub release tag
    kubectl apply --server-side -f \
      "https://github.com/k-orc/openstack-resource-controller/releases/download/${ORC_VERSION}/install.yaml"
    ```

=== "Helm"

    Install [Helm](https://helm.sh/docs/intro/install/) before using this method.
    ORC publishes two OCI charts: `orc-crds` for the CRDs and aggregated RBAC
    ClusterRoles, and `orc` for the controller and its RBAC.

    Install the CRD chart first, then the controller chart. Choose the same
    published version for both charts, without the leading `v`. Check the
    available versions on Quay:
    [`orc-crds`](https://quay.io/repository/orc/helm/orc-crds?tab=tags) and
    [`orc`](https://quay.io/repository/orc/helm/orc?tab=tags).

    ```bash
    ORC_CHART_VERSION='X.Y.Z' # Replace with a version published for both charts
    helm install orc-crds oci://quay.io/orc/helm/orc-crds \
      --namespace orc-system --create-namespace --version "${ORC_CHART_VERSION}" &&
    helm install orc oci://quay.io/orc/helm/orc \
      --namespace orc-system --create-namespace --version "${ORC_CHART_VERSION}"
    ```

    Both Helm releases are recorded in `orc-system` in this example, but the
    CRDs themselves are cluster-scoped. If you choose a different namespace for
    either release, use that release's namespace when upgrading or uninstalling.
    For an existing installation, use `helm list --all-namespaces` to find the
    release names and namespaces.

    To pass controller flags, set `extraArgs` in a values file for the `orc`
    chart. For example, to watch only `team-a` and `team-b`:

    ```yaml
    extraArgs:
      - --namespace=team-a
      - --namespace=team-b
    ```

    If you save this as `orc-values.yaml`, add `--values orc-values.yaml` to
    `helm install orc`. See the chart READMEs for
    [`orc`](https://github.com/k-orc/openstack-resource-controller/blob/main/charts/orc/README.md)
    and [`orc-crds`](https://github.com/k-orc/openstack-resource-controller/blob/main/charts/orc-crds/README.md)
    for more values.

=== "OperatorHub (OLM)"

    ORC is available on [OperatorHub.io](https://operatorhub.io/operator/orc)
    through the [Operator Lifecycle Manager](https://olm.operatorframework.io)
    (OLM). If OLM is not already installed, follow the
    [OLM QuickStart](https://olm.operatorframework.io/docs/getting-started/)
    to set it up with `operator-sdk olm install`.

    Before subscribing, confirm that the `operators` namespace has a global
    OperatorGroup (the QuickStart default is `global-operators`) and that the
    `operatorhubio-catalog` CatalogSource in `olm` is ready:

    ```bash
    kubectl get operatorgroup -n operators
    kubectl get catalogsource operatorhubio-catalog -n olm \
      -o jsonpath='{.status.connectionState.lastObservedState}{"\n"}'
    ```

    The catalog connection state should be `READY`. These instructions use the
    OperatorHub.io catalog, not a distribution's embedded catalog.

    Apply the Subscription from OperatorHub:

    ```bash
    kubectl apply -f https://operatorhub.io/install/orc.yaml
    ```

    This creates the `my-orc` Subscription in `operators` and subscribes to the
    `alpha` channel. The controller also runs in `operators`. OLM approves
    InstallPlans automatically by default. To require approval for the initial
    install as well as future updates, download the Subscription manifest and
    set `spec.installPlanApproval: Manual` before applying it. To review and
    approve the plan, see the **OperatorHub (OLM)** tab under [Upgrading](#upgrading).

For development or testing from a checkout, see the
[local development quickstart](development/quickstart.md).

## Verifying the Installation

For OperatorHub installations, first check which ClusterServiceVersion (CSV)
OLM installed:

```bash
kubectl get subscription my-orc -n operators \
  -o jsonpath='{.status.installedCSV}{"\n"}'
kubectl get csv -n operators
```

The named CSV should reach the `Succeeded` phase. If there is no installed CSV
and you chose manual approval, check for a pending InstallPlan using the
**OperatorHub (OLM)** tab under [Upgrading](#upgrading).

For all methods, confirm that the controller rollout completed and Kubernetes
serves the ORC API:

```bash
ORC_NAMESPACE=orc-system # Use operators for OperatorHub installations
ORC_DEPLOYMENT=orc-controller-manager
kubectl rollout status -n "${ORC_NAMESPACE}" "deployment/${ORC_DEPLOYMENT}" --timeout=5m
kubectl api-resources --api-group=openstack.k-orc.cloud
```

If you used a custom controller namespace or changed the Deployment name (for
example, through the Helm release name or `fullnameOverride`), substitute those
values. Kubernetes should list ORC resource kinds such as `Server` and `Network`.

## Configuration Options

See [Controller Configuration](reference/configuration.md) for controller
flags, including namespace scoping, CA certificates, and log verbosity.

## Upgrading

Use the same method you installed with. Before upgrading, check the
[changelog](changelog.md) and [version-specific upgrade notes](howto/upgrading.md)
for breaking changes. If the notes call for staging spec changes, complete
those changes before upgrading the controller or approving the OLM InstallPlan.

Do not uninstall ORC or delete its CRDs to upgrade: deleting a CRD also deletes
the custom resources of that type.

=== "kubectl"

    Set `ORC_VERSION` to the target [GitHub release tag](https://github.com/k-orc/openstack-resource-controller/releases),
    including the leading `v`, then apply its manifest:

    ```bash
    ORC_VERSION='vX.Y.Z' # Replace with the target release tag
    kubectl apply --server-side -f \
      "https://github.com/k-orc/openstack-resource-controller/releases/download/${ORC_VERSION}/install.yaml"
    ```

    The release manifest lists the CRDs before the controller Deployment. One
    apply updates both, but it is not atomic and does not wait for the controller
    rollout. If the apply reports errors, resolve them and reapply the same manifest
    before verifying the upgrade.

=== "Helm"

    Helm does not upgrade CRDs in a chart's `crds/` directory. Apply the target
    CRDs separately. Then upgrade `orc-crds` to update its aggregated RBAC
    ClusterRoles and `orc` to roll out the controller.

    Use the same target chart version for both releases, without a leading `v`.
    If either release has a different name or namespace, use its original name
    and namespace (see `helm list --all-namespaces`). Include any values files or
    other overrides you want to retain on the corresponding `helm upgrade` command.

    The example pulls the chart first and runs `helm show crds` on the local
    archive so OCI pull messages do not end up in `orc-crds.yaml`.

    ```bash
    ORC_CHART_VERSION='X.Y.Z' # Replace with a version published for both charts
    helm pull oci://quay.io/orc/helm/orc-crds --version "${ORC_CHART_VERSION}" &&
    helm show crds "./orc-crds-${ORC_CHART_VERSION}.tgz" > orc-crds.yaml &&
    kubectl apply --server-side -f orc-crds.yaml &&
    helm upgrade orc-crds oci://quay.io/orc/helm/orc-crds \
      --namespace orc-system --version "${ORC_CHART_VERSION}" &&
    helm upgrade orc oci://quay.io/orc/helm/orc \
      --namespace orc-system --version "${ORC_CHART_VERSION}"
    ```

=== "OperatorHub (OLM)"

    OLM upgrades ORC when the catalog offers a newer version in the subscribed
    channel and an upgrade path from the installed version. OLM handles the CRD
    and controller updates; do not apply a GitHub release manifest or Helm charts
    over an OLM installation.

    Check the Subscription for its channel, approval policy, and status. Substitute
    the Subscription name and namespace if they differ from the defaults:

    ```bash
    kubectl get subscription my-orc -n operators -o yaml
    ```

    With `spec.installPlanApproval: Automatic` (the default), OLM approves the
    InstallPlan. Set `spec.installPlanApproval: Manual` in your Subscription to
    review future updates before OLM installs them. For manual approval, find the
    InstallPlan referenced by the Subscription:

    ```bash
    kubectl get subscription my-orc -n operators \
      -o jsonpath='{.status.installPlanRef.name}{"\n"}'
    kubectl get installplans -n operators
    ```

    Inspect the plan and confirm that it is pending approval and lists the
    expected ORC CSV and any dependencies:

    ```bash
    ORC_INSTALL_PLAN='install-xxxxx' # Replace with the pending InstallPlan name
    kubectl describe installplan "${ORC_INSTALL_PLAN}" -n operators
    ```

    Approve the plan only after reviewing it:

    ```bash
    kubectl patch installplan "${ORC_INSTALL_PLAN}" -n operators \
      --type merge -p '{"spec":{"approved":true}}'
    ```

    See the [OLM Subscription documentation](https://olm.operatorframework.io/docs/concepts/crds/subscription/)
    for more on channels and approval.

### Verify the upgrade

Repeat the [installation verification steps](#verifying-the-installation).
For OLM, confirm that the Subscription's `status.installedCSV` names the
intended version and that the CSV reached `Succeeded`. Check that existing ORC
resources still report their expected conditions.

## Uninstalling

!!! warning

    Keep the controller and its OpenStack credentials in place until ORC has
    finished deleting its custom resources. Removing either too early can
    leave custom resources stuck in deletion and OpenStack resources orphaned.

Review the ORC resources across all namespaces before deleting them. The
following commands delete all ORC custom resources in the cluster and may
cause ORC to delete the OpenStack resources it manages:

```bash
kubectl get openstack --all-namespaces
kubectl delete openstack --all --all-namespaces --wait=false
kubectl get openstack --all-namespaces
```

Repeat the last check until no ORC resources remain. Then remove any OpenStack
credential Secrets you created for ORC that are no longer used, and uninstall
ORC using the method you installed with:

=== "kubectl"

    Use the manifest for the version currently installed, not the `latest`
    download. This deletes the CRDs and the `orc-system` namespace as well as
    the controller and its RBAC. Deleting a CRD deletes any remaining custom
    resources of that type. Check that nothing else uses the namespace before
    deleting it.

    ```bash
    ORC_VERSION='vX.Y.Z' # Replace with the currently installed release tag
    kubectl delete -f \
      "https://github.com/k-orc/openstack-resource-controller/releases/download/${ORC_VERSION}/install.yaml"
    ```

=== "Helm"

    ```bash
    helm uninstall orc --namespace orc-system
    helm uninstall orc-crds --namespace orc-system
    ```

    Use the original name and namespace of each release. Helm removes the
    controller and chart-managed RBAC, but retains the CRDs. Delete those CRDs
    separately only if you no longer need the ORC API and have confirmed that
    no ORC resources remain.

=== "OperatorHub (OLM)"

    Look up the installed CSV before deleting the Subscription:

    ```bash
    kubectl get subscription my-orc -n operators \
      -o jsonpath='{.status.installedCSV}{"\n"}'
    ```

    Delete the Subscription first so OLM stops managing updates, then delete
    the installed CSV:

    ```bash
    ORC_CSV='orc-csv-name' # Replace with the name returned above
    kubectl delete subscription my-orc -n operators &&
    kubectl delete csv "${ORC_CSV}" -n operators
    ```

    Deleting the Subscription alone does not remove the controller. Deleting
    the CSV removes the controller and CSV-derived RBAC, but OLM retains the
    CRDs and resources shipped separately in the bundle. Follow the
    [OLM uninstall guide](https://olm.operatorframework.io/docs/tasks/uninstall-operator/)
    for further cleanup. If you customized the Subscription name or namespace,
    substitute those values in the commands.

## Next Steps

Once ORC is installed, follow the [Tutorial](getting-started.md) to deploy your first server.
