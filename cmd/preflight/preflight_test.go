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

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"go.uber.org/mock/gomock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/scope"
)

func newClient(t *testing.T, objects ...client.Object) *fake.ClientBuilder {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := orcv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...)
}

func TestRouterRoutes(t *testing.T) {
	live := []routers.Route{
		{DestinationCIDR: "10.1.0.0/16", NextHop: "192.0.2.3"},
		{DestinationCIDR: "10.0.0.0/16", NextHop: "192.0.2.2"},
	}
	staged := []orcv1alpha1.RouterRoute{
		{Destination: "10.0.0.0/16", NextHop: "192.0.2.2"},
		{Destination: "10.1.0.0/16", NextHop: "192.0.2.3"},
	}
	for _, tc := range []struct {
		name     string
		stored   []orcv1alpha1.RouterRoute
		live     []routers.Route
		readErr  error
		want     verdict
		wantText string
	}{
		{name: "omission would clear routes", live: live, want: actionRequired, wantText: "destination: 10.0.0.0/16"},
		{name: "staged routes match in any order", stored: staged, live: live, want: ready},
		{name: "explicitly empty live field", live: []routers.Route{}, want: ready},
		{name: "missing live field", want: blocked, wantText: "did not return routes"},
		{name: "lookup failure", readErr: errors.New("permission denied"), want: blocked, wantText: "permission denied"},
		{name: "unrepresentable routes", live: []routers.Route{live[0], {DestinationCIDR: live[0].DestinationCIDR, NextHop: "192.0.2.4"}}, want: blocked, wantText: "more than one route has destination"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := &orcv1alpha1.Router{
				ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "edge"},
				Spec:       orcv1alpha1.RouterSpec{Resource: &orcv1alpha1.RouterResourceSpec{Routes: tc.stored}},
				Status:     orcv1alpha1.RouterStatus{ID: ptr.To("router-id")},
			}
			k8s := newClient(t, obj).Build()
			scopes := scope.NewMockScopeFactory(gomock.NewController(t))
			scopes.NetworkClient.EXPECT().GetRouter(gomock.Any(), "router-id").Return(&routers.Router{Routes: tc.live}, tc.readErr)
			result := newReport("v2.6.0", "v3.0.0-pre1")
			scan(t.Context(), k8s, scopes, []migrationCheck{checkRouterRoutes}, &result)
			assertResult(t, result, tc.want, tc.wantText)
		})
	}
}

func TestFlavorExtraSpecs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		stored   []orcv1alpha1.FlavorExtraSpec
		live     map[string]string
		want     verdict
		wantText string
	}{
		{name: "omission would delete extra specs", live: map[string]string{"hw:cpu_policy": "dedicated"}, want: actionRequired, wantText: "value: dedicated"},
		{name: "stored value differs", stored: []orcv1alpha1.FlavorExtraSpec{{Name: "hw:cpu_policy", Value: "shared"}}, live: map[string]string{"hw:cpu_policy": "dedicated"}, want: actionRequired, wantText: "value: dedicated"},
		{name: "staged specs match", stored: []orcv1alpha1.FlavorExtraSpec{{Name: "hw:cpu_policy", Value: "dedicated"}}, live: map[string]string{"hw:cpu_policy": "dedicated"}, want: ready},
		{name: "explicitly empty live field", live: map[string]string{}, want: ready},
		{name: "missing live field", want: blocked, wantText: "did not return extra_specs"},
		{name: "unrepresentable extra spec", live: map[string]string{"hw:cpu_policy": strings.Repeat("a", 256)}, want: blocked, wantText: "longer than 255"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := &orcv1alpha1.Flavor{
				ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "compute"},
				Spec:       orcv1alpha1.FlavorSpec{Resource: &orcv1alpha1.FlavorResourceSpec{ExtraSpecs: tc.stored}},
				Status:     orcv1alpha1.FlavorStatus{ID: ptr.To("flavor-id")},
			}
			k8s := newClient(t, obj).Build()
			scopes := scope.NewMockScopeFactory(gomock.NewController(t))
			scopes.ComputeClient.EXPECT().GetFlavor(gomock.Any(), "flavor-id").Return(&flavors.Flavor{ExtraSpecs: tc.live}, nil)
			result := newReport("v2.6.0", "v3.0.0-pre1")
			scan(t.Context(), k8s, scopes, []migrationCheck{checkFlavorExtraSpecs}, &result)
			assertResult(t, result, tc.want, tc.wantText)
		})
	}
}

func TestIncompleteInventory(t *testing.T) {
	k8s := newClient(t).WithInterceptorFuncs(interceptor.Funcs{
		List: func(_ context.Context, _ client.WithWatch, _ client.ObjectList, _ ...client.ListOption) error {
			return errors.New("permission denied")
		},
	}).Build()
	result := newReport("v2.6.0", "v3.0.0-pre1")
	scan(t.Context(), k8s, nil, []migrationCheck{checkRouterRoutes}, &result)
	assertResult(t, result, blocked, "Cannot list objects across all namespaces")
}

func TestManagedObjectsWithoutIDBlockButUnmanagedObjectsAreSkipped(t *testing.T) {
	unmanaged := &orcv1alpha1.Router{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "unmanaged"},
		Spec:       orcv1alpha1.RouterSpec{ManagementPolicy: orcv1alpha1.ManagementPolicyUnmanaged},
	}
	managed := &orcv1alpha1.Router{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "managed"},
		Spec:       orcv1alpha1.RouterSpec{ManagementPolicy: orcv1alpha1.ManagementPolicyManaged, Resource: &orcv1alpha1.RouterResourceSpec{}},
	}
	result := newReport("v2.6.0", "v3.0.0-pre1")
	scan(t.Context(), newClient(t, unmanaged, managed).Build(), nil, []migrationCheck{checkRouterRoutes}, &result)
	assertResult(t, result, blocked, "No status.id")
	if len(result.Findings) != 1 || result.Findings[0].Name != "managed" {
		t.Fatalf("unexpected findings: %+v", result.Findings)
	}
}

func TestRegisteredUpgradePathChecksBothFields(t *testing.T) {
	path := upgradePath{from: "v2.6.0", to: "v3.0.0-pre1"}
	checks, supported := migrations[path]
	if !supported {
		t.Fatal("expected the prototype upgrade path to be registered")
	}
	checkedKinds := map[string]bool{}
	k8s := newClient(t).WithInterceptorFuncs(interceptor.Funcs{
		List: func(_ context.Context, _ client.WithWatch, list client.ObjectList, _ ...client.ListOption) error {
			switch list.(type) {
			case *orcv1alpha1.FlavorList:
				checkedKinds["Flavor"] = true
			case *orcv1alpha1.RouterList:
				checkedKinds["Router"] = true
			default:
				t.Fatalf("unexpected list type: %T", list)
			}
			return nil
		},
	}).Build()
	result := newReport(path.from, path.to)
	scan(t.Context(), k8s, nil, checks, &result)
	assertResult(t, result, ready, "")
	if !checkedKinds["Flavor"] || !checkedKinds["Router"] {
		t.Fatalf("incomplete check selection: %v", checkedKinds)
	}
}

func TestUnsupportedPath(t *testing.T) {
	var out bytes.Buffer
	code := run(t.Context(), []string{"--from=v2.5.0", "--to=v3.0.0-pre1"}, &out, io.Discard)
	if code != 2 || !strings.Contains(out.String(), "Unsupported upgrade path") {
		t.Fatalf("exit %d, output: %s", code, &out)
	}
}

func TestBlockedTakesPrecedence(t *testing.T) {
	result := newReport("v2.6.0", "v3.0.0-pre1")
	result.add(finding{Status: actionRequired})
	result.add(finding{Status: blocked})
	result.add(finding{Status: actionRequired})
	if result.Status != blocked {
		t.Fatalf("got %q, want %q", result.Status, blocked)
	}
}

func assertResult(t *testing.T, result report, want verdict, wantText string) {
	t.Helper()
	if result.Status != want {
		t.Fatalf("status %q, want %q; findings: %+v", result.Status, want, result.Findings)
	}
	var out bytes.Buffer
	exit := printReport(&out, io.Discard, result)
	wantExit := map[verdict]int{ready: 0, actionRequired: 1, blocked: 2}[want]
	if exit != wantExit {
		t.Fatalf("exit %d, want %d; output: %s", exit, wantExit, &out)
	}
	var decoded report
	if err := yaml.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), wantText) && (len(decoded.Findings) == 0 || !strings.Contains(decoded.Findings[0].Message, wantText)) {
		t.Fatalf("output does not contain %q: %s", wantText, &out)
	}
	hasSuggestion := len(decoded.Findings) > 0 && decoded.Findings[0].Suggested != nil
	if hasSuggestion != (want == actionRequired) {
		t.Fatalf("unexpected suggestion; output: %s", &out)
	}
}
