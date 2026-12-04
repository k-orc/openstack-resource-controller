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

// Command immutable-crd-generator adds CEL validation for +orc:immutableOnCreate
// markers to the CRDs emitted by controller-gen.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apiserver/pkg/cel"
	"sigs.k8s.io/yaml"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
)

const (
	immutableMarker = "+orc:immutableOnCreate"
	resourceSuffix  = "ResourceSpec"
	validationsKey  = "x-kubernetes-validations"
)

var simpleJSONName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)

func main() {
	if err := generate("api/v1alpha1", "config/crd/bases"); err != nil {
		fmt.Fprintln(os.Stderr, "immutable-crd-generator:", err)
		os.Exit(1)
	}
}

func generate(apiDir, crdDir string) error {
	markers, err := collectMarkers(apiDir)
	if err != nil {
		return err
	}
	paths, err := filepath.Glob(filepath.Join(crdDir, orcv1alpha1.GroupName+"_*.yaml"))
	if err != nil {
		return err
	}

	type rewrite struct {
		path string
		data []byte
	}
	var rewrites []rewrite
	matched := make(map[string]bool)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		obj := &unstructured.Unstructured{}
		if err := yaml.UnmarshalStrict(data, obj); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		kind, _, err := unstructured.NestedString(obj.Object, "spec", "names", "kind")
		if err != nil {
			return fmt.Errorf("read kind in %s: %w", path, err)
		}
		fields := markers[kind]
		if len(fields) == 0 {
			continue
		}
		if matched[kind] {
			return fmt.Errorf("multiple CRDs found for %s", kind)
		}
		if err := addValidations(obj, fields); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		out, err := yaml.Marshal(obj)
		if err != nil {
			return fmt.Errorf("encode %s: %w", path, err)
		}
		rewrites = append(rewrites, rewrite{path, append([]byte("---\n"), out...)})
		matched[kind] = true
	}
	for kind := range markers {
		if !matched[kind] {
			return fmt.Errorf("no generated CRD found for %s%s", kind, resourceSuffix)
		}
	}
	for _, r := range rewrites {
		if err := os.WriteFile(r.path, r.data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// collectMarkers maps CRD kind to JSON field names. Markers are allowed only on
// named, serialized fields of a <Kind>ResourceSpec type.
func collectMarkers(dir string) (map[string][]string, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no Go API files found in %s", dir)
	}
	markers := make(map[string][]string)
	fset := token.NewFileSet()
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if err := collectFileMarkers(file, fset, markers); err != nil {
			return nil, err
		}
	}
	for kind := range markers {
		slices.Sort(markers[kind])
	}
	return markers, nil
}

func collectFileMarkers(file *ast.File, fset *token.FileSet, markers map[string][]string) error {
	used := make(map[token.Pos]bool)
	for _, decl := range file.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.TYPE {
			continue
		}
		for _, spec := range genDecl.Specs {
			typ := spec.(*ast.TypeSpec)
			kind, ok := strings.CutSuffix(typ.Name.Name, resourceSuffix)
			if !ok || kind == "" {
				continue
			}
			st, ok := typ.Type.(*ast.StructType)
			if !ok {
				continue
			}
			for _, field := range st.Fields.List {
				if field.Doc == nil {
					continue
				}
				for _, comment := range field.Doc.List {
					if commentText(comment) != immutableMarker {
						continue
					}
					name := jsonFieldName(field)
					if !simpleJSONName.MatchString(name) || len(field.Names) != 1 || !field.Names[0].IsExported() {
						return fmt.Errorf("%s: %s requires a named, exported field with a simple JSON name",
							fset.Position(comment.Pos()), immutableMarker)
					}
					if slices.Contains(markers[kind], name) {
						return fmt.Errorf("%s: duplicate %s for %s.%s",
							fset.Position(comment.Pos()), immutableMarker, typ.Name.Name, name)
					}
					markers[kind] = append(markers[kind], name)
					used[comment.Pos()] = true
				}
			}
		}
	}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(commentText(comment), immutableMarker) && !used[comment.Pos()] {
				return fmt.Errorf("%s: use %s without arguments on a direct field of a resource spec",
					fset.Position(comment.Pos()), immutableMarker)
			}
		}
	}
	return nil
}

func commentText(comment *ast.Comment) string {
	return strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
}

func jsonFieldName(field *ast.Field) string {
	if field.Tag == nil {
		return ""
	}
	tag, err := strconv.Unquote(field.Tag.Value)
	if err != nil {
		return ""
	}
	name, _, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ",")
	return name
}

func addValidations(crd *unstructured.Unstructured, fields []string) error {
	versions, found, err := unstructured.NestedSlice(crd.Object, "spec", "versions")
	if err != nil || !found || len(versions) == 0 {
		return fmt.Errorf("expected spec.versions to be a nonempty list")
	}
	for _, entry := range versions {
		version, ok := entry.(map[string]any)
		if !ok {
			return fmt.Errorf("expected an object in spec.versions")
		}
		if err := addVersionValidations(version, fields); err != nil {
			return fmt.Errorf("version %v: %w", version["name"], err)
		}
	}
	return unstructured.SetNestedSlice(crd.Object, versions, "spec", "versions")
}

func addVersionValidations(version map[string]any, fields []string) error {
	root, _, _ := unstructured.NestedMap(version, "schema", "openAPIV3Schema")
	spec, _, _ := unstructured.NestedMap(root, "properties", "spec")
	resource, _, _ := unstructured.NestedMap(spec, "properties", "resource")
	if resource["type"] != "object" {
		return fmt.Errorf("expected an object schema at spec.resource")
	}
	if !required(root, "spec") || spec["nullable"] == true || resource["nullable"] == true ||
		!resourceRequiredOnUpdate(spec) {
		return fmt.Errorf("spec.resource must be required on both sides of managed updates")
	}

	rules, _, err := unstructured.NestedSlice(resource, validationsKey)
	if err != nil {
		return err
	}
	// Keep object-level rules first, then generated and explicit field rules.
	insertAt := len(rules)
	for i, entry := range rules {
		rule, ok := entry.(map[string]any)
		if !ok {
			return fmt.Errorf("expected an object in %s", validationsKey)
		}
		if path, ok := rule["fieldPath"].(string); ok {
			insertAt = min(insertAt, i)
			if slices.Contains(fields, strings.TrimPrefix(path, ".")) {
				return fmt.Errorf("spec.resource%s already has a parent-scoped field rule", path)
			}
		}
	}

	generated := make([]any, 0, len(fields))
	for _, name := range fields {
		field, found, err := unstructured.NestedMap(resource, "properties", name)
		if err != nil || !found {
			return fmt.Errorf("no schema for spec.resource.%s", name)
		}
		if field["nullable"] == true {
			return fmt.Errorf("spec.resource.%s must be non-nullable", name)
		}
		ident, ok := cel.Escape(name)
		if !ok {
			return fmt.Errorf("spec.resource.%s is not a valid CEL field name", name)
		}
		const rule = "has(self.%[1]s) == has(oldSelf.%[1]s) && (!has(self.%[1]s) || self.%[1]s == oldSelf.%[1]s)"
		generated = append(generated, map[string]any{
			"rule":      fmt.Sprintf(rule, ident),
			"message":   name + " is immutable",
			"fieldPath": "." + name,
		})
	}
	resource[validationsKey] = slices.Insert(rules, insertAt, generated...)
	return unstructured.SetNestedMap(version, resource,
		"schema", "openAPIV3Schema", "properties", "spec", "properties", "resource")
}

func required(schema map[string]any, field string) bool {
	fields, _, _ := unstructured.NestedStringSlice(schema, "required")
	return slices.Contains(fields, field)
}

// The resource spec is optional in the schema because unmanaged objects do not
// have one. These checks enforce the managed resource invariant from api.template.
func resourceRequiredOnUpdate(spec map[string]any) bool {
	if required(spec, "resource") {
		return true
	}
	policy, _, _ := unstructured.NestedMap(spec, "properties", "managementPolicy")
	values, _, _ := unstructured.NestedStringSlice(policy, "enum")
	return policy["default"] == "managed" && policy["nullable"] != true &&
		len(values) == 2 && slices.Contains(values, "managed") && slices.Contains(values, "unmanaged") &&
		hasRule(policy, "self == oldSelf") &&
		hasRule(spec, "self.managementPolicy == 'managed' ? has(self.resource) : true") &&
		hasRule(spec, "self.managementPolicy == 'unmanaged' ? !has(self.resource) : true")
}

func hasRule(schema map[string]any, expression string) bool {
	rules, _, _ := unstructured.NestedSlice(schema, validationsKey)
	for _, entry := range rules {
		if rule, ok := entry.(map[string]any); ok && rule["rule"] == expression {
			return true
		}
	}
	return false
}
