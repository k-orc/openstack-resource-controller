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

// Package upgrade tests in-place CRD upgrades from published ORC releases.
// Each test starts an API server with historical CRDs from testdata, creates
// objects as an older release would, then installs the current CRDs from
// config/crd/bases and verifies that the objects survive.
package upgrade

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
)

const (
	serverCRDName  = "servers.openstack.k-orc.cloud"
	serverCRDFile  = "openstack.k-orc.cloud_servers.yaml"
	serverFinalize = "openstack.k-orc.cloud/server"
	serverID       = "265c9e4f-0f5a-46e4-9f3f-fb8de25ae134"
	fieldManager   = "upgrade-test"
	schemaTimeout  = 30 * time.Second

	serverGroup orcv1alpha1.KubernetesNameRef = "my-server-group"
)

var currentCRDDir = filepath.Join("..", "..", "config", "crd", "bases")

// v2ServerManifest is a Server as written for ORC v2.6.0, using the
// top-level serverGroupRef.
const v2ServerManifest = `
apiVersion: openstack.k-orc.cloud/v1alpha1
kind: Server
metadata:
  name: NAME
  namespace: default
spec:
  cloudCredentialsRef:
    cloudName: openstack
    secretName: openstack-clouds
  managementPolicy: managed
  resource:
    imageRef: my-image
    flavorRef: my-flavor
    ports:
    - portRef: my-port
    serverGroupRef: my-server-group
`

func startEnv(t *testing.T, crdDir string) client.Client {
	t.Helper()
	g := NewWithT(t)

	testScheme := runtime.NewScheme()
	g.Expect(scheme.AddToScheme(testScheme)).To(Succeed())
	g.Expect(apiextensionsv1.AddToScheme(testScheme)).To(Succeed())
	g.Expect(orcv1alpha1.AddToScheme(testScheme)).To(Succeed())

	testEnv := &envtest.Environment{
		CRDDirectoryPaths:     []string{crdDir},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := testEnv.Start()
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() { g.Expect(testEnv.Stop()).To(Succeed()) })

	k8sClient, err := client.New(cfg, client.Options{Scheme: testScheme})
	g.Expect(err).NotTo(HaveOccurred())
	return k8sClient
}

// installServerCRD replaces the spec of the installed Server CRD with the one
// found in crdDir.
func installServerCRD(ctx context.Context, g Gomega, k8sClient client.Client, crdDir string) {
	data, err := os.ReadFile(filepath.Join(crdDir, serverCRDFile))
	g.Expect(err).NotTo(HaveOccurred())
	newCRD := &apiextensionsv1.CustomResourceDefinition{}
	g.Expect(yaml.Unmarshal(data, newCRD)).To(Succeed())

	crd := &apiextensionsv1.CustomResourceDefinition{}
	g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: serverCRDName}, crd)).To(Succeed())
	crd.Spec = newCRD.Spec
	g.Expect(k8sClient.Update(ctx, crd)).To(Succeed())
}

func v2Server(g Gomega, name string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	g.Expect(yaml.Unmarshal([]byte(v2ServerManifest), &obj.Object)).To(Succeed())
	obj.SetName(name)
	return obj
}

// applyStrict applies obj with server-side apply and strict field
// validation, as kubectl does by default.
func applyStrict(ctx context.Context, k8sClient client.Client, obj *unstructured.Unstructured) error {
	return k8sClient.Patch(ctx, obj.DeepCopy(), client.Apply,
		client.FieldOwner(fieldManager), client.ForceOwnership, client.FieldValidation("Strict"))
}

// createAsController creates a Server from the v2.6.0 manifest and records
// the state that the ORC controller adds to it: a finalizer and status.id.
func createAsController(ctx context.Context, g Gomega, k8sClient client.Client, name string) types.UID {
	g.Expect(applyStrict(ctx, k8sClient, v2Server(g, name))).To(Succeed())

	server := &unstructured.Unstructured{}
	server.SetGroupVersionKind(orcv1alpha1.SchemeGroupVersion.WithKind("Server"))
	key := types.NamespacedName{Namespace: "default", Name: name}
	g.Expect(k8sClient.Get(ctx, key, server)).To(Succeed())

	server.SetFinalizers([]string{serverFinalize})
	g.Expect(k8sClient.Update(ctx, server)).To(Succeed())

	g.Expect(unstructured.SetNestedField(server.Object, serverID, "status", "id")).To(Succeed())
	g.Expect(k8sClient.Status().Update(ctx, server)).To(Succeed())

	return server.GetUID()
}

func getServer(ctx context.Context, g Gomega, k8sClient client.Client, name string) *orcv1alpha1.Server {
	server := &orcv1alpha1.Server{}
	g.Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: "default", Name: name}, server)).To(Succeed())
	return server
}

// deprecatedServerGroupRef reads the deprecated top-level serverGroupRef.
func deprecatedServerGroupRef(server *orcv1alpha1.Server) *orcv1alpha1.KubernetesNameRef {
	if server.Spec.Resource == nil {
		return nil
	}
	return server.Spec.Resource.ServerGroupRef //nolint:staticcheck // Testing the deprecated field
}

// TestServerUpgradeFromV2 installs the current CRDs over v2.6.0 CRDs and
// verifies that a v2.6.0 Server keeps its desired and operational state, and
// that its v2.6.0 manifest still applies.
func TestServerUpgradeFromV2(t *testing.T) {
	g := NewWithT(t)
	ctx := context.Background()
	k8sClient := startEnv(t, filepath.Join("testdata", "v2.6.0"))

	const name = "v2-server"
	uid := createAsController(ctx, g, k8sClient, name)

	installServerCRD(ctx, g, k8sClient, currentCRDDir)

	// Wait for the new schema to take effect: the moved field only exists
	// in the current schema.
	g.Eventually(func(g Gomega) {
		obj := v2Server(g, "schema-probe")
		g.Expect(unstructured.SetNestedField(obj.Object, map[string]any{"serverGroupRef": "probe"},
			"spec", "resource", "schedulerHints")).To(Succeed())
		unstructured.RemoveNestedField(obj.Object, "spec", "resource", "serverGroupRef")
		g.Expect(applyStrict(ctx, k8sClient, obj)).To(Succeed())
	}).WithTimeout(schemaTimeout).Should(Succeed())

	server := getServer(ctx, g, k8sClient, name)
	g.Expect(server.UID).To(Equal(uid))
	g.Expect(server.Finalizers).To(ConsistOf(serverFinalize))
	g.Expect(server.Spec.ManagementPolicy).To(Equal(orcv1alpha1.ManagementPolicyManaged))
	g.Expect(server.Status.ID).To(HaveValue(Equal(serverID)))
	g.Expect(deprecatedServerGroupRef(server)).To(HaveValue(Equal(serverGroup)))

	// The unmodified v2.6.0 manifest still applies
	g.Expect(applyStrict(ctx, k8sClient, v2Server(g, name))).To(Succeed())

	// A v2.6.0 manifest still creates new objects
	g.Expect(applyStrict(ctx, k8sClient, v2Server(g, "v2-server-new"))).To(Succeed())

	// The reference can move to schedulerHints without changing its value
	moved := v2Server(g, name)
	unstructured.RemoveNestedField(moved.Object, "spec", "resource", "serverGroupRef")
	g.Expect(unstructured.SetNestedField(moved.Object, map[string]any{"serverGroupRef": "my-server-group"},
		"spec", "resource", "schedulerHints")).To(Succeed())
	g.Expect(applyStrict(ctx, k8sClient, moved)).To(Succeed())

	server = getServer(ctx, g, k8sClient, name)
	g.Expect(server.UID).To(Equal(uid))
	g.Expect(server.Status.ID).To(HaveValue(Equal(serverID)))
	g.Expect(deprecatedServerGroupRef(server)).To(BeNil())
	g.Expect(server.Spec.Resource.SchedulerHints.ServerGroupRef).To(HaveValue(Equal(serverGroup)))
}

// TestServerUpgradeFromV2ThroughPre1 installs the v3.0.0-pre1 CRDs over
// v2.6.0 CRDs, then the current CRDs. The pre1 schema does not contain the
// top-level serverGroupRef, so the API server prunes it when reading. It is
// lost from objects written under the pre1 schema, and reappears on objects
// that were not.
func TestServerUpgradeFromV2ThroughPre1(t *testing.T) {
	g := NewWithT(t)
	ctx := context.Background()
	k8sClient := startEnv(t, filepath.Join("testdata", "v2.6.0"))

	const (
		untouched = "untouched"
		written   = "written"
	)
	untouchedUID := createAsController(ctx, g, k8sClient, untouched)
	writtenUID := createAsController(ctx, g, k8sClient, written)

	installServerCRD(ctx, g, k8sClient, filepath.Join("testdata", "v3.0.0-pre1"))

	// pre1 rejects the v2.6.0 manifest under strict field validation
	g.Eventually(func() error {
		return applyStrict(ctx, k8sClient, v2Server(g, "pre1-probe"))
	}).WithTimeout(schemaTimeout).Should(MatchError(ContainSubstring("serverGroupRef")))

	// The stored field is hidden when reading through the pre1 schema
	g.Expect(deprecatedServerGroupRef(getServer(ctx, g, k8sClient, untouched))).To(BeNil())

	// Write the object through the pre1 schema, as the controller does
	// when it updates status. The update must change the object, or the
	// API server does not write it.
	server := getServer(ctx, g, k8sClient, written)
	server.Status.Conditions = []metav1.Condition{{
		Type:               orcv1alpha1.ConditionAvailable,
		Status:             metav1.ConditionTrue,
		Reason:             orcv1alpha1.ConditionReasonSuccess,
		LastTransitionTime: metav1.Now(),
	}}
	g.Expect(k8sClient.Status().Update(ctx, server)).To(Succeed())

	installServerCRD(ctx, g, k8sClient, currentCRDDir)

	g.Eventually(func(g Gomega) {
		server := getServer(ctx, g, k8sClient, untouched)
		g.Expect(deprecatedServerGroupRef(server)).To(HaveValue(Equal(serverGroup)))
		g.Expect(server.UID).To(Equal(untouchedUID))
		g.Expect(server.Status.ID).To(HaveValue(Equal(serverID)))
	}).WithTimeout(schemaTimeout).Should(Succeed())

	server = getServer(ctx, g, k8sClient, written)
	g.Expect(server.UID).To(Equal(writtenUID))
	g.Expect(server.Finalizers).To(ConsistOf(serverFinalize))
	g.Expect(server.Status.ID).To(HaveValue(Equal(serverID)))
	g.Expect(deprecatedServerGroupRef(server)).To(BeNil())

	// Re-applying the v2.6.0 manifest restores the reference
	g.Expect(applyStrict(ctx, k8sClient, v2Server(g, written))).To(Succeed())
	server = getServer(ctx, g, k8sClient, written)
	g.Expect(deprecatedServerGroupRef(server)).To(HaveValue(Equal(serverGroup)))
}
