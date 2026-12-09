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
	"errors"
	"fmt"
	"net"
	"regexp"
	"unicode/utf8"

	"sigs.k8s.io/controller-runtime/pkg/client"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/scope"
)

func checkFlavorExtraSpecs(ctx context.Context, k8s client.Reader, resolve resolveScope, r *report) {
	check := fieldCheck[*orcv1alpha1.Flavor, orcv1alpha1.FlavorExtraSpec]{
		kind: "Flavor", field: "extraSpecs", list: &orcv1alpha1.FlavorList{},
		inspect: func(obj *orcv1alpha1.Flavor) (fieldSpec[orcv1alpha1.FlavorExtraSpec], error) {
			spec := fieldSpec[orcv1alpha1.FlavorExtraSpec]{policy: obj.Spec.ManagementPolicy, id: obj.Status.ID}
			if obj.Spec.Resource != nil {
				spec.values = obj.Spec.Resource.ExtraSpecs
			} else if spec.policy != orcv1alpha1.ManagementPolicyUnmanaged {
				return spec, errors.New("Managed Flavor has no spec.resource")
			}
			return spec, nil
		},
		read:     readFlavorExtraSpecs,
		compare:  func(a, b orcv1alpha1.FlavorExtraSpec) int { return cmp.Compare(a.Name, b.Name) },
		validate: validateFlavorExtraSpecs,
	}
	check.run(ctx, k8s, resolve, r)
}

func readFlavorExtraSpecs(ctx context.Context, cloud scope.Scope, id string) ([]orcv1alpha1.FlavorExtraSpec, error) {
	compute, err := cloud.NewComputeClient()
	if err != nil {
		return nil, err
	}
	flavor, err := compute.GetFlavor(ctx, id)
	if err != nil {
		return nil, err
	}
	if flavor.ExtraSpecs == nil {
		return nil, errors.New("Nova did not return extra_specs; cannot distinguish missing data from an empty map")
	}
	specs := make([]orcv1alpha1.FlavorExtraSpec, 0, len(flavor.ExtraSpecs))
	for name, value := range flavor.ExtraSpecs {
		specs = append(specs, orcv1alpha1.FlavorExtraSpec{Name: name, Value: value})
	}
	return specs, nil
}

var extraSpecName = regexp.MustCompile(`^[a-zA-Z0-9-_:. ]+$`)

// Validate against the v3.0.0-pre1 Flavor CRD before suggesting a value.
func validateFlavorExtraSpecs(specs []orcv1alpha1.FlavorExtraSpec) error {
	if len(specs) > 128 {
		return fmt.Errorf("extraSpecs contains %d entries; the target allows at most 128", len(specs))
	}
	for _, spec := range specs {
		if utf8.RuneCountInString(spec.Name) > 255 || !extraSpecName.MatchString(spec.Name) {
			return fmt.Errorf("invalid extra spec name %q", spec.Name)
		}
		if utf8.RuneCountInString(spec.Value) > 255 {
			return fmt.Errorf("extra spec %q has a value longer than 255 characters", spec.Name)
		}
	}
	return nil
}

func checkRouterRoutes(ctx context.Context, k8s client.Reader, resolve resolveScope, r *report) {
	check := fieldCheck[*orcv1alpha1.Router, orcv1alpha1.RouterRoute]{
		kind: "Router", field: "routes", list: &orcv1alpha1.RouterList{},
		inspect: func(obj *orcv1alpha1.Router) (fieldSpec[orcv1alpha1.RouterRoute], error) {
			spec := fieldSpec[orcv1alpha1.RouterRoute]{policy: obj.Spec.ManagementPolicy, id: obj.Status.ID}
			if obj.Spec.Resource != nil {
				spec.values = obj.Spec.Resource.Routes
			} else if spec.policy != orcv1alpha1.ManagementPolicyUnmanaged {
				return spec, errors.New("Managed Router has no spec.resource")
			}
			return spec, nil
		},
		read: readRouterRoutes,
		compare: func(a, b orcv1alpha1.RouterRoute) int {
			return cmp.Or(cmp.Compare(a.Destination, b.Destination), cmp.Compare(a.NextHop, b.NextHop))
		},
		validate: validateRouterRoutes,
	}
	check.run(ctx, k8s, resolve, r)
}

func readRouterRoutes(ctx context.Context, cloud scope.Scope, id string) ([]orcv1alpha1.RouterRoute, error) {
	network, err := cloud.NewNetworkClient()
	if err != nil {
		return nil, err
	}
	router, err := network.GetRouter(ctx, id)
	if err != nil {
		return nil, err
	}
	if router.Routes == nil {
		return nil, errors.New("Neutron did not return routes; cannot distinguish missing data from an empty list")
	}
	routes := make([]orcv1alpha1.RouterRoute, 0, len(router.Routes))
	for _, route := range router.Routes {
		routes = append(routes, orcv1alpha1.RouterRoute{
			Destination: orcv1alpha1.CIDR(route.DestinationCIDR),
			NextHop:     orcv1alpha1.IPvAny(route.NextHop),
		})
	}
	return routes, nil
}

// The v3.0.0-pre1 Router CRD keys routes by destination, not by next hop.
func validateRouterRoutes(routes []orcv1alpha1.RouterRoute) error {
	if len(routes) > 64 {
		return fmt.Errorf("routes contains %d entries; the target allows at most 64", len(routes))
	}
	destinations := make(map[orcv1alpha1.CIDR]struct{}, len(routes))
	for _, route := range routes {
		if _, _, err := net.ParseCIDR(string(route.Destination)); err != nil || len(route.Destination) > 49 {
			return fmt.Errorf("invalid route destination %q", route.Destination)
		}
		if net.ParseIP(string(route.NextHop)) == nil || len(route.NextHop) > 45 {
			return fmt.Errorf("invalid next hop for route %q", route.Destination)
		}
		if _, found := destinations[route.Destination]; found {
			return fmt.Errorf("more than one route has destination %q", route.Destination)
		}
		destinations[route.Destination] = struct{}{}
	}
	return nil
}
