package main

import (
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"text/template"

	"github.com/k-orc/openstack-resource-controller/v3/internal/generate/textutil"
)

const (
	defaultAPIVersion = "v1alpha1"
	printColumnString = "string"
)

//go:embed data/api.template
var api_template string

//go:embed data/adapter.template
var adapter_template string

//go:embed data/controller.template
var controller_template string

//go:embed data/PROJECT.template
var project_template string

//go:embed data/kuttl-test.yaml.template
var kuttl_test_template string

//go:embed data/config-crd-kustomization.yaml.template
var crd_kustomization_template string

//go:embed data/config-samples-kustomization.yaml.template
var samples_kustomization_template string

//go:embed data/config-rbac-aggregate-view.yaml.template
var rbac_aggregate_view_template string

//go:embed data/config-rbac-aggregate-edit.yaml.template
var rbac_aggregate_edit_template string

//go:embed data/internal-osclients-mock-doc.go.template
var mock_doc_template string

type specExtraValidation struct {
	Rule    string
	Message string
}

type additionalPrintColumn struct {
	Name        string
	Type        string
	JSONPath    string
	Description string
}

type templateFields struct {
	APIVersion             string
	Name                   string
	NameLower              string
	IsNotNamed             bool
	SpecExtraType          string
	StatusExtraType        string
	SpecExtraValidations   []specExtraValidation
	AdditionalPrintColumns []additionalPrintColumn
	// NOTE: this is temporary until we migrate the controllers to use a dedicated client
	// New controllers should not set this field
	ExistingOSClient bool
	// UsesNameAsID indicates that this resource uses its name as the ID instead of a UUID.
	// When true, the UUID validation will be omitted from the Import.ID field.
	// Default is false (uses UUID).
	UsesNameAsID bool
	// NoResourceID indicates this is a relationship resource without an
	// OpenStack-assigned ID. When true, the generator omits import.id,
	// status.ID, and the ID print column from the generated API types.
	NoResourceID bool

	// ResourceIDValidations indicates the ID of this resource has special validation requirements instead of
	// the default UUID format.
	ResourceIDValidations []string

	// ResourceNameMaxLength is the maximum length of the OpenStack
	// resource name, if it is shorter than the maximum length of
	// metadata.name. When set, metadata.name is validated against it if
	// spec.resource.name is not set, because metadata.name is then used as
	// the OpenStack resource name.
	ResourceNameMaxLength int
}

// keystoneMappedIDValidations accepts both standard UUID-form Keystone IDs and
// 64-character SHA-256 mapped public IDs used by some LDAP-backed Keystone
// deployments. See keystone.identity.id_generators.sha256.
//
// The UUID alternative allows omitted hyphens, matching kube-openapi's `uuid`
// format validation, which the shared default rule used before this resource
// had its own validations. 32 characters is therefore the shortest accepted
// ID: an unhyphenated UUID.
var keystoneMappedIDValidations = []string{
	"Pattern=`^([0-9a-fA-F]{8}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{12}|[0-9a-fA-F]{64})$`",
	"MinLength=32",
	"MaxLength=64",
}

var resources []templateFields = []templateFields{
	{
		Name:                  "Domain",
		ResourceNameMaxLength: 64,
		ResourceIDValidations: []string{
			"Pattern=`^[a-zA-Z0-9-]+$`",
			"MinLength=1",
			"MaxLength=64",
		},
	},
	{
		Name:             "Flavor",
		ExistingOSClient: true,
		ResourceIDValidations: []string{
			// Remove negative lookahead/behind from nova regex `^(?! )[a-zA-Z0-9. _-]+(?<! )$`
			// because api-server doesn't allow it.
			"Pattern=`^[a-zA-Z0-9._-]([a-zA-Z0-9. _-]*[a-zA-Z0-9._-])?$`",
			"MinLength=1",
			"MaxLength=255",
		},
	},
	{
		Name: "FloatingIP",
		AdditionalPrintColumns: []additionalPrintColumn{
			{
				Name:        "Address",
				Type:        printColumnString,
				JSONPath:    ".status.resource.floatingIP",
				Description: "Allocated IP address",
			},
		},
		IsNotNamed:       true, // FloatingIP is not named in OpenStack
		ExistingOSClient: true,
	},
	{
		Name: "Image",
		SpecExtraValidations: []specExtraValidation{
			{
				Rule:    "!has(self.__import__) ? has(self.resource.content) : true",
				Message: "resource content must be specified when not importing",
			},
		},
		StatusExtraType:  "ImageStatusExtra",
		ExistingOSClient: true,
	},
	{
		Name:             "Network",
		ExistingOSClient: true,
	},
	{
		Name: "Port",
		AdditionalPrintColumns: []additionalPrintColumn{
			{
				Name:        "Addresses",
				Type:        printColumnString,
				JSONPath:    ".status.resource.fixedIPs[*].ip",
				Description: "Allocated IP addresses",
			},
		},
		ExistingOSClient: true,
	},
	{
		Name:                  "Project",
		ResourceNameMaxLength: 64,
		ExistingOSClient:      true,
	},
	{
		Name:                  "Role",
		ResourceNameMaxLength: 64,
	},
	{
		Name:         "RoleAssignment",
		IsNotNamed:   true,
		NoResourceID: true,
	},
	{
		Name:             "Router",
		ExistingOSClient: true,
	},
	{
		Name:             "SecurityGroup",
		ExistingOSClient: true,
	},
	{
		Name:             "Server",
		ExistingOSClient: true,
	},
	{
		Name:             "ServerGroup",
		ExistingOSClient: true,
	},
	{
		Name:             "Subnet",
		ExistingOSClient: true,
	},
	{
		Name: "SubnetPool",
	},
	{
		Name:             "Trunk",
		ExistingOSClient: true,
	},
	{
		Name:                  "User",
		ResourceIDValidations: keystoneMappedIDValidations,
	},
	{
		Name: "Volume",
	},
	{
		Name: "VolumeSnapshot",
	},
	{
		Name: "VolumeType",
	},
	{
		Name: "Service",
	},
	{
		Name: "ShareNetwork",
	},
	{
		Name:         "KeyPair",
		UsesNameAsID: true, // Keypairs uses name as ID, not UUID
	},
	{
		Name:                  "Group",
		ResourceNameMaxLength: 64,
		ResourceIDValidations: keystoneMappedIDValidations,
	},
	{
		Name:       "Endpoint",
		IsNotNamed: true,
	},
	{
		Name: "AddressScope",
	},
	{
		Name: "ApplicationCredential",
	},
	{
		Name: "Region",
		// Region has no "name" field, but the ID is used as the name
		// We want to use "IsNotNamed", because we do not have a "name" field.
		// But, we want "UsesNameAsID", because the ID is a unique name and not an UUID.
		UsesNameAsID: true,
		IsNotNamed:   true,
	},
	{
		Name: "DNSZone",
	},
	{
		Name: "RecordSet",
	},
	{
		Name:                  "Lease",
		ResourceNameMaxLength: 80,
	},
	{
		Name:       "RegisteredLimit",
		IsNotNamed: true,
	},
	{
		Name:       "Limit",
		IsNotNamed: true,
		AdditionalPrintColumns: []additionalPrintColumn{
			{
				Name:        "Resource",
				Type:        printColumnString,
				JSONPath:    ".status.resource.resourceName",
				Description: "The name of the resource this limit is associated with",
			},
			{
				Name:        "Limit",
				Type:        "integer",
				JSONPath:    ".status.resource.resourceLimit",
				Description: "The override value of this limit",
			},
			{
				Name:        "Policy",
				Type:        printColumnString,
				JSONPath:    ".spec.managementPolicy",
				Description: "Whether this limit is imported",
			},
		},
	},
	{
		Name: "HostAggregate",
		ResourceIDValidations: []string{
			"MaxLength=10",
			`XValidation:rule="self.matches('^[1-9][0-9]{0,9}$') && int(self) <= 2147483647"`,
		},
	},
	{
		Name:         "SwiftContainer",
		UsesNameAsID: true,
		SpecExtraValidations: []specExtraValidation{
			{
				Rule: "!has(self.__import__) || !has(self.__import__.id) || " +
					"(size(self.__import__.id) > 0 && !self.__import__.id.contains('/'))",
				Message: "spec.import.id must be a non-empty Swift container name without '/'",
			},
		},
	},
}

// These resources won't be generated
var specialResources []templateFields = []templateFields{
	{
		Name:             "RouterInterface",
		ExistingOSClient: true,
	},
}

func main() {
	apiTemplate := template.Must(template.New("api").Parse(api_template))
	adapterTemplate := template.Must(template.New("adapter").Parse(adapter_template))
	controllerTemplate := template.Must(template.New("controller").Parse(controller_template))
	projectTemplate := template.Must(template.New("project").Parse(project_template))
	kuttlTestTemplate := template.Must(template.New("kuttl-test").Parse(kuttl_test_template))
	funcMap := template.FuncMap{"plural": textutil.Pluralize}
	crdKustomizationTemplate := template.Must(
		template.New("crd-kustomization").Funcs(funcMap).Parse(crd_kustomization_template))
	samplesKustomizationTemplate := template.Must(
		template.New("samples-kustomization").Parse(samples_kustomization_template))
	mockDocTemplate := template.Must(template.New("mock-doc").Parse(mock_doc_template))
	rbacAggregateViewTemplate := template.Must(
		template.New("rbac-aggregate-view").Funcs(funcMap).Parse(rbac_aggregate_view_template))
	rbacAggregateEditTemplate := template.Must(
		template.New("rbac-aggregate-edit").Funcs(funcMap).Parse(rbac_aggregate_edit_template))

	addDefaults(resources)
	addDefaults(specialResources)

	for i := range resources {
		resource := &resources[i]

		apiPath := filepath.Join("api", resource.APIVersion, "zz_generated."+resource.NameLower+"-resource.go")
		if err := writeTemplate(apiPath, apiTemplate, resource); err != nil {
			panic(err)
		}

		controllerDirPath := filepath.Join("internal", "controllers", resource.NameLower)
		if _, err := os.Stat(controllerDirPath); os.IsNotExist(err) {
			err = os.Mkdir(controllerDirPath, 0o755)
			if err != nil {
				panic(err)
			}
		}

		adapterPath := filepath.Join(controllerDirPath, "zz_generated.adapter.go")
		if err := writeTemplate(adapterPath, adapterTemplate, resource); err != nil {
			panic(err)
		}

		controllerPath := filepath.Join(controllerDirPath, "zz_generated.controller.go")
		if err := writeTemplate(controllerPath, controllerTemplate, resource); err != nil {
			panic(err)
		}
	}

	// NOTE: some resources needs special handling.
	// Let's add them now and sort the resulting slice alphabetically by resource name.
	allResources := slices.Concat(resources, specialResources)
	sort.Slice(allResources, func(i, j int) bool {
		return allResources[i].Name < allResources[j].Name
	})

	if err := writeTemplate("PROJECT", projectTemplate, allResources); err != nil {
		panic(err)
	}

	if err := writeTemplate("kuttl-test.yaml", kuttlTestTemplate, allResources); err != nil {
		panic(err)
	}

	crdKustomizationPath := filepath.Join("config", "crd", "kustomization.yaml")
	if err := writeTemplate(crdKustomizationPath, crdKustomizationTemplate, allResources); err != nil {
		panic(err)
	}

	samplesKustomizationPath := filepath.Join("config", "samples", "kustomization.yaml")
	if err := writeTemplate(samplesKustomizationPath, samplesKustomizationTemplate, allResources); err != nil {
		panic(err)
	}

	rbacAggregateViewPath := filepath.Join("config", "rbac", "aggregate_view_role.yaml")
	if err := writeTemplate(rbacAggregateViewPath, rbacAggregateViewTemplate, allResources); err != nil {
		panic(err)
	}

	rbacAggregateEditPath := filepath.Join("config", "rbac", "aggregate_edit_role.yaml")
	if err := writeTemplate(rbacAggregateEditPath, rbacAggregateEditTemplate, allResources); err != nil {
		panic(err)
	}

	mockDocPath := filepath.Join("internal", "osclients", "mock", "doc.go")
	if err := writeTemplate(mockDocPath, mockDocTemplate, allResources); err != nil {
		panic(err)
	}
}

func addDefaults(resources []templateFields) {
	for i := range resources {
		resource := &resources[i]

		if resource.APIVersion == "" {
			resource.APIVersion = defaultAPIVersion
		}

		resource.NameLower = strings.ToLower(resource.Name)
	}
}

type ResourceType interface {
	*templateFields | []templateFields
}

func writeTemplate[T ResourceType](path string, tmpl *template.Template, resource T) (err error) {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, file.Close())
	}()

	err = writeAutogeneratedHeader(file)
	if err != nil {
		return err
	}

	return tmpl.Execute(file, resource)
}

func writeAutogeneratedHeader(f *os.File) error {
	var commentPrefix string

	switch filepath.Ext(f.Name()) {
	case ".go":
		commentPrefix = "//"
	case ".yaml", ".yml":
		commentPrefix = "#"
	default:
		commentPrefix = "#"
	}

	header := commentPrefix + " Code generated by resource-generator. DO NOT EDIT.\n"
	_, err := f.WriteString(header)

	return err
}
