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
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

const apiSource = `package v1alpha1

type WidgetResourceSpec struct {
	// +optional
	// +orc:immutableOnCreate
	AvailabilityZone *string ` + "`json:\"zone,omitempty\"`" + `

	// +required
	// +orc:immutableOnCreate
	Size int ` + "`json:\"size\"`" + `

	// +optional
	// +kubebuilder:default=false
	// +orc:immutableOnCreate
	Enabled *bool ` + "`json:\"enabled,omitempty\"`" + `
}
`

const widgetCRD = `---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
spec:
  names:
    kind: Widget
  versions:
  - name: v1alpha1
    schema:
      openAPIV3Schema:
        required: [spec]
        properties:
          spec:
            properties:
              managementPolicy:
                type: string
                default: managed
                enum: [managed, unmanaged]
                x-kubernetes-validations:
                - rule: self == oldSelf
              resource:
                type: object
                properties:
                  zone:
                    type: string
                  shared:
                    type: boolean
                  size:
                    type: integer
                  enabled:
                    type: boolean
                    default: false
                required: [size]
                x-kubernetes-validations:
                - rule: has(self.zone) || has(self.shared)
                  message: specify a zone or sharing policy
                - rule: '!has(oldSelf.shared) || !oldSelf.shared || (has(self.shared) && self.shared)'
                  message: shared cannot be disabled
                  fieldPath: .shared
            x-kubernetes-validations:
            - rule: "self.managementPolicy == 'managed' ? has(self.resource) : true"
            - rule: "self.managementPolicy == 'unmanaged' ? !has(self.resource) : true"
`

func TestGenerate(t *testing.T) {
	apiDir, crdDir := t.TempDir(), t.TempDir()
	writeFixture(t, filepath.Join(apiDir, "widget_types.go"), apiSource)
	path := filepath.Join(crdDir, "openstack.k-orc.cloud_widgets.yaml")
	writeFixture(t, path, widgetCRD)

	if err := generate(apiDir, crdDir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	crd := &unstructured.Unstructured{}
	if err := yaml.UnmarshalStrict(data, crd); err != nil {
		t.Fatal(err)
	}
	versions, _, err := unstructured.NestedSlice(crd.Object, "spec", "versions")
	if err != nil || len(versions) != 1 {
		t.Fatalf("expected one version: %v, %v", versions, err)
	}
	rules, _, err := unstructured.NestedSlice(versions[0].(map[string]any),
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "resource", validationsKey)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"rule": "has(self.zone) || has(self.shared)", "message": "specify a zone or sharing policy"},
		map[string]any{
			"rule":      "has(self.enabled) == has(oldSelf.enabled) && (!has(self.enabled) || self.enabled == oldSelf.enabled)",
			"message":   "enabled is immutable",
			"fieldPath": ".enabled",
		},
		map[string]any{
			"rule":      "has(self.size) == has(oldSelf.size) && (!has(self.size) || self.size == oldSelf.size)",
			"message":   "size is immutable",
			"fieldPath": ".size",
		},
		map[string]any{
			"rule":      "has(self.zone) == has(oldSelf.zone) && (!has(self.zone) || self.zone == oldSelf.zone)",
			"message":   "zone is immutable",
			"fieldPath": ".zone",
		},
		map[string]any{
			"rule":      "!has(oldSelf.shared) || !oldSelf.shared || (has(self.shared) && self.shared)",
			"message":   "shared cannot be disabled",
			"fieldPath": ".shared",
		},
	}
	if !reflect.DeepEqual(rules, want) {
		t.Fatalf("parent rules = %#v, want %#v", rules, want)
	}
}

func TestGenerateRejectsUnmappedOrUnsafeMarkers(t *testing.T) {
	for _, tt := range []struct {
		name, before, after, want string
	}{
		{"unmatched kind", "kind: Widget", "kind: Other", "no generated CRD found for WidgetResourceSpec"},
		{"unmatched field", "                  zone:", "                  label:", "no schema for spec.resource.zone"},
		{"nullable field", "                  zone:\n",
			"                  zone:\n                    nullable: true\n", "non-nullable"},
		{"unguarded parent", "has(self.resource) : true", "true : true", "spec.resource must be required"},
		{"unprotected policy", "self == oldSelf", "true", "spec.resource must be required"},
		{"conflicting rule", "fieldPath: .shared", "fieldPath: .zone", "already has a parent-scoped field rule"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			apiDir, crdDir := t.TempDir(), t.TempDir()
			writeFixture(t, filepath.Join(apiDir, "widget_types.go"), apiSource)
			path := filepath.Join(crdDir, "openstack.k-orc.cloud_widgets.yaml")
			input := strings.Replace(widgetCRD, tt.before, tt.after, 1)
			writeFixture(t, path, input)

			if err := generate(apiDir, crdDir); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("generate() error = %v, want %q", err, tt.want)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != input {
				t.Fatal("generation modified the input despite rejecting the marker")
			}
		})
	}
}

func TestCollectMarkersRejectsUnsupportedPlacement(t *testing.T) {
	for _, tt := range []struct {
		name, before, after, want string
	}{
		{"nested type", "WidgetResourceSpec", "WidgetDetails", "direct field of a resource spec"},
		{"argument", immutableMarker, immutableMarker + "=true", "without arguments"},
		{"skipped JSON field", "zone,omitempty", "-", "simple JSON name"},
		{"duplicate", immutableMarker, immutableMarker + "\n\t// " + immutableMarker, "duplicate"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fset := token.NewFileSet()
			src := strings.Replace(apiSource, tt.before, tt.after, 1)
			file, err := parser.ParseFile(fset, "widget_types.go", src, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			err = collectFileMarkers(file, fset, map[string][]string{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("collectFileMarkers() error = %v, want %q", err, tt.want)
			}
		})
	}
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
