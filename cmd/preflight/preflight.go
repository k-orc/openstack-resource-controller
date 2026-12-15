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
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/scope"
)

type verdict string

const (
	ready          verdict = "Ready"
	actionRequired verdict = "Action required"
	blocked        verdict = "Blocked"
)

type report struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	Status   verdict   `json:"status"`
	Checked  int       `json:"checked"`
	Findings []finding `json:"findings,omitempty"`
}

type finding struct {
	Status    verdict        `json:"status"`
	Kind      string         `json:"kind,omitempty"`
	Namespace string         `json:"namespace,omitempty"`
	Name      string         `json:"name,omitempty"`
	Field     string         `json:"field,omitempty"`
	Message   string         `json:"message"`
	Stored    any            `json:"stored,omitempty"`
	Live      any            `json:"live,omitempty"`
	Suggested map[string]any `json:"suggested,omitempty"`
}

func newReport(from, to string) report {
	return report{From: from, To: to, Status: ready}
}

func (r *report) add(f finding) {
	r.Findings = append(r.Findings, f)
	if f.Status == blocked || r.Status == ready {
		r.Status = f.Status
	}
}

type upgradePath struct{ from, to string }
type migrationCheck func(context.Context, client.Reader, resolveScope, *report)
type resolveScope func(context.Context, orcv1alpha1.CloudCredentialsRefProvider) (scope.Scope, error)

var migrations = map[upgradePath][]migrationCheck{
	{from: "v2.6.0", to: "v3.0.0-pre1"}: {checkFlavorExtraSpecs, checkRouterRoutes},
}

func scan(ctx context.Context, k8s client.Client, scopes scope.Factory, checks []migrationCheck, result *report) {
	resolve := func(ctx context.Context, obj orcv1alpha1.CloudCredentialsRefProvider) (scope.Scope, error) {
		return scopes.NewClientScopeFromObject(ctx, k8s, logr.Discard(), obj)
	}
	for _, check := range checks {
		check(ctx, k8s, resolve, result)
	}
	slices.SortFunc(result.Findings, func(a, b finding) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Field, b.Field))
	})
}

type cloudObject interface {
	client.Object
	orcv1alpha1.CloudCredentialsRefProvider
}

type fieldSpec[V any] struct {
	policy orcv1alpha1.ManagementPolicy
	id     *string
	values []V
}

// fieldCheck compares an order-independent list that the target controller
// reconciles to match the spec. Omission means an empty list for these fields.
type fieldCheck[O cloudObject, V comparable] struct {
	kind, field string
	list        client.ObjectList
	inspect     func(O) (fieldSpec[V], error)
	read        func(context.Context, scope.Scope, string) ([]V, error)
	compare     func(V, V) int
	validate    func([]V) error
}

func (c fieldCheck[O, V]) run(ctx context.Context, k8s client.Reader, resolve resolveScope, r *report) {
	f := finding{Kind: c.kind, Field: "spec.resource." + c.field, Status: blocked}
	if err := k8s.List(ctx, c.list); err != nil {
		f.Message = fmt.Sprintf("Cannot list objects across all namespaces: %v", err)
		r.add(f)
		return
	}
	if c.list.GetContinue() != "" {
		f.Message = "Kubernetes returned an incomplete object list"
		r.add(f)
		return
	}
	objects, err := meta.ExtractList(c.list)
	if err != nil {
		f.Message = fmt.Sprintf("Cannot read object list: %v", err)
		r.add(f)
		return
	}
	for _, object := range objects {
		obj, ok := object.(O)
		if !ok {
			f.Message = fmt.Sprintf("Unexpected object type: %T", object)
			r.add(f)
			continue
		}
		c.check(ctx, obj, resolve, r)
	}
}

func (c fieldCheck[O, V]) check(ctx context.Context, obj O, resolve resolveScope, r *report) {
	f := finding{Kind: c.kind, Namespace: obj.GetNamespace(), Name: obj.GetName(), Field: "spec.resource." + c.field, Status: blocked}
	spec, err := c.inspect(obj)
	if err != nil {
		f.Message = err.Error()
		r.add(f)
		return
	}
	if spec.policy == orcv1alpha1.ManagementPolicyUnmanaged {
		return
	}
	if !obj.GetDeletionTimestamp().IsZero() {
		f.Message = "Object is being deleted; wait for deletion to complete and rerun preflight"
		r.add(f)
		return
	}
	id := ptr.Deref(spec.id, "")
	if id == "" {
		f.Message = "No status.id; cannot identify the existing OpenStack resource"
		r.add(f)
		return
	}
	cloud, err := resolve(ctx, obj)
	if err != nil {
		// Errors parsing clouds.yaml may include credential material.
		f.Message = "Cannot load or authenticate with the object's cloud credentials"
		r.add(f)
		return
	}
	live, err := c.read(ctx, cloud, id)
	if err != nil {
		f.Message = fmt.Sprintf("Cannot read live field: %v", err)
		r.add(f)
		return
	}
	stored := append([]V{}, spec.values...)
	slices.SortFunc(stored, c.compare)
	slices.SortFunc(live, c.compare)
	if err := c.validate(live); err != nil {
		f.Stored, f.Live = stored, live
		f.Message = fmt.Sprintf("Live values cannot be staged: %v", err)
		r.add(f)
		return
	}
	r.Checked++
	if slices.Equal(stored, live) {
		return
	}
	f.Status = actionRequired
	f.Stored, f.Live = stored, live
	f.Message = "The target controller would change the live values to match the stored spec"
	f.Suggested = map[string]any{"spec": map[string]any{"resource": map[string]any{c.field: live}}}
	r.add(f)
}
