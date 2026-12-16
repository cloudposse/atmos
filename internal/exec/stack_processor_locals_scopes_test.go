package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

const scopedLocalsAtmosYAML = `base_path: "./"
components:
  terraform:
    base_path: "components/terraform"
  helmfile:
    base_path: "components/helmfile"
stacks:
  base_path: "stacks"
  included_paths: ["deploy/**/*"]
  name_template: "{{ .vars.stage }}"
templates:
  settings:
    enabled: true
`

const scopedLocalsStack = `locals:
  namespace: acme
  environment: dev
  tier: root
  name_prefix: "{{ .locals.namespace }}-{{ .locals.environment }}"
vars:
  stage: dev
terraform:
  locals:
    backend_bucket: "{{ .locals.namespace }}-tfstate"
    shared: from-terraform
    tier: section
  vars:
    section_bucket: "{{ .locals.backend_bucket }}"
helmfile:
  locals:
    hf_only: helmfile-value
components:
  terraform:
    vpc:
      locals:
        vpc_type: production
        shared: from-component
        label: "{{ .locals.name_prefix }}-{{ .locals.vpc_type }}"
      vars:
        name: "{{ .locals.name_prefix }}-{{ .locals.vpc_type }}-vpc"
        bucket: "{{ .locals.backend_bucket }}"
        shared: "{{ .locals.shared }}"
        label: "{{ .locals.label }}"
    plain:
      vars:
        name: "{{ .locals.name_prefix }}"
        shared: "{{ .locals.shared }}"
        mixed: "{{ .locals.name_prefix }}-{{ .locals.backend_bucket }}-{{ .atmos_component }}"
    mixscope:
      vars:
        tier_stage: "{{ .locals.tier }}-{{ .vars.stage }}"
        payload:
          locals:
            label: "{{ .locals.name_prefix }}-{{ .atmos_component }}"
  helmfile:
    echo:
      vars:
        cross_type: "{{ .locals.backend_bucket }}"
        hf: "{{ .locals.hf_only }}"
        mixed: "{{ .locals.namespace }}-{{ .locals.hf_only }}-{{ .locals.backend_bucket }}-{{ .atmos_component }}"
`

// writeScopedLocalsProject writes a project whose manifest uses root, section, and component locals.
func writeScopedLocalsProject(t *testing.T, edition string) string {
	t.Helper()
	dir := t.TempDir()
	atmosYAML := scopedLocalsAtmosYAML
	if edition != "" {
		atmosYAML += "edition: \"" + edition + "\"\n"
	}
	files := map[string]string{
		"atmos.yaml": atmosYAML,
		filepath.Join("stacks", "deploy", "dev.yaml"):                    scopedLocalsStack,
		filepath.Join("components", "terraform", "vpc", "main.tf"):       "",
		filepath.Join("components", "helmfile", "echo", "helmfile.yaml"): "",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return dir
}

func describeScopedLocalsVars(t *testing.T, component string) map[string]any {
	t.Helper()
	section, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:        component,
		Stack:            "dev",
		ProcessTemplates: true,
	})
	require.NoError(t, err)
	vars, ok := section["vars"].(map[string]any)
	require.True(t, ok)
	return vars
}

// TestScopedLocals_DescribeComponent verifies which locals a component's templates see.
func TestScopedLocals_DescribeComponent(t *testing.T) {
	tests := []struct {
		name    string
		edition string
		vpc     map[string]any
		plain   map[string]any
		echo    map[string]any
	}{
		{
			name: "root, section, and component locals are scoped",
			vpc: map[string]any{
				// Root locals combine with component locals in one template.
				"name": "acme-dev-production-vpc",
				// Section locals reach the components of that type.
				"bucket": "acme-tfstate",
				// A component local wins over a section local of the same name.
				"shared": "from-component",
				// A component local can reference root locals.
				"label": "acme-dev-production",
			},
			// A component without locals of its own still sees the root and section locals in a
			// template that can only be rendered with the component's context.
			plain: map[string]any{"name": "acme-dev", "shared": "from-terraform", "mixed": "acme-dev-acme-tfstate-plain"},
			// A Helmfile component cannot read the Terraform section's locals.
			echo: map[string]any{"hf": "helmfile-value", "cross_type": "<no value>", "mixed": "acme-helmfile-value-<no value>-echo"},
		},
		{
			name:    "earlier editions keep the flat locals map",
			edition: "2026-12-01",
			vpc: map[string]any{
				"name":   "<no value>-production-vpc",
				"bucket": "acme-tfstate",
				"shared": "from-terraform",
				// The component local is not resolved, so its template text is inserted as is.
				"label": "{{ .locals.name_prefix }}-{{ .locals.vpc_type }}",
			},
			// A deferred template gives a component without locals of its own no locals at all.
			plain: map[string]any{"name": "acme-dev", "shared": "from-terraform", "mixed": "<no value>-<no value>-plain"},
			echo:  map[string]any{"hf": "helmfile-value", "cross_type": "acme-tfstate", "mixed": "<no value>-<no value>-<no value>-echo"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolateUserDirs(t)
			t.Chdir(writeScopedLocalsProject(t, tc.edition))

			vpc := describeScopedLocalsVars(t, "vpc")
			for key, want := range tc.vpc {
				assert.Equal(t, want, vpc[key], "vpc var %q", key)
			}
			// The terraform section's own vars see the terraform locals in both editions.
			assert.Equal(t, "acme-tfstate", vpc["section_bucket"])

			plain := describeScopedLocalsVars(t, "plain")
			for key, want := range tc.plain {
				assert.Equal(t, want, plain[key], "plain var %q", key)
			}

			echo := describeScopedLocalsVars(t, "echo")
			for key, want := range tc.echo {
				assert.Equal(t, want, echo[key], "echo var %q", key)
			}
		})
	}
}

// TestScopedLocals_MixedExpressionsKeepScopedLocals verifies an expression that references both a
// scoped local and another field sees the scoped local, and a nested payload key named locals does not
// hide a deferred reference to the root and section locals.
func TestScopedLocals_MixedExpressionsKeepScopedLocals(t *testing.T) {
	isolateUserDirs(t)
	t.Chdir(writeScopedLocalsProject(t, ""))

	vars := describeScopedLocalsVars(t, "mixscope")

	// The terraform section local overrides the root local; the root var is rendered alongside it.
	assert.Equal(t, "section-dev", vars["tier_stage"])
	payload, ok := vars["payload"].(map[string]any)
	require.True(t, ok)
	nested, ok := payload["locals"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "acme-dev-mixscope", nested["label"])
}

func TestHasDeferredLocalsReference(t *testing.T) {
	in := &manifestLocalsInput{delims: delimiters.Default()}
	tests := []struct {
		name  string
		value map[string]any
		want  bool
	}{
		{name: "a template that still references locals", value: map[string]any{"vars": map[string]any{"a": "{{ .locals.x }}-{{ .atmos_component }}"}}, want: true},
		{name: "a reference inside a list", value: map[string]any{"vars": []any{"plain", "{{ .locals.x }}-{{ .vars.y }}"}}, want: true},
		{name: "references only in the locals section", value: map[string]any{"locals": map[string]any{"a": "{{ .locals.x }}"}}},
		{name: "a payload key named locals is inspected", value: map[string]any{"vars": map[string]any{"payload": map[string]any{"locals": map[string]any{"label": "{{ .locals.x }}-{{ .atmos_component }}"}}}}, want: true},
		{name: "templates without locals", value: map[string]any{"vars": map[string]any{"a": "{{ .atmos_component }}"}}},
		{name: "text without template delimiters", value: map[string]any{"vars": map[string]any{"a": "see .locals.x", "n": 1}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, hasDeferredLocalsReference(in, tc.value))
		})
	}
}

func TestScopeComponentLocals_CircularLocalsFail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manifest.yaml")
	content := "locals: {root: r}\ncomponents:\n  terraform:\n    app:\n      locals:\n        a: \"{{ .locals.b }}\"\n        b: \"{{ .locals.a }}\"\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: dir}

	_, err := ProcessYAMLConfigFileWithOptions(config, dir, path, StackLoadOptions{})

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrLocalsCircularDep)
}

func TestLocalsScopesEnabled_InvalidEditionPin(t *testing.T) {
	_, err := localsScopesEnabled(&schema.AtmosConfiguration{Edition: "not-a-date"})
	require.Error(t, err)

	enabled, err := localsScopesEnabled(nil)
	require.NoError(t, err)
	assert.True(t, enabled)
}

func TestRenderLocalsString(t *testing.T) {
	context := map[string]any{
		"locals": map[string]any{"name": "acme", "list": []any{"a", "b"}},
		"vars":   map[string]any{"stage": "dev"},
	}
	// The file-wide context holds the root-level locals, which the scoped locals override.
	rootContext := map[string]any{
		"locals": map[string]any{"name": "root", "list": []any{"a", "b"}},
		"vars":   map[string]any{"stage": "dev"},
	}
	// A file-wide context with the same locals as the scoped context has nothing to preserve.
	sameContext := map[string]any{"locals": context["locals"], "vars": context["vars"]}
	in := &manifestLocalsInput{relativeFilePath: "deploy/dev.yaml", filePath: "deploy/dev.yaml", delims: delimiters.Default(), context: rootContext}
	sameIn := &manifestLocalsInput{relativeFilePath: "deploy/dev.yaml", filePath: "deploy/dev.yaml", delims: delimiters.Default(), context: sameContext}
	custom := delimiters.Delimiters{Left: "[[", Right: "]]"}

	tests := []struct {
		name    string
		value   string
		in      *manifestLocalsInput
		context map[string]any
		want    any
	}{
		{name: "no template", value: "plain", in: in, want: "plain"},
		{name: "plain locals reference keeps its type", value: "{{ .locals.list }}", in: in, want: []any{"a", "b"}},
		{name: "missing plain locals reference stays", value: "{{ .locals.missing }}", in: in, want: "{{ .locals.missing }}"},
		{name: "plain reference outside locals stays", value: "{{ .vars.stage }}", in: in, want: "{{ .vars.stage }}"},
		{name: "locals-only template renders", value: "{{ .locals.name }}-x", in: in, want: "acme-x"},
		{name: "mixed template with a scoped local renders", value: "{{ .locals.name }}-{{ .vars.stage }}", in: in, want: "acme-dev"},
		{name: "template function over a scoped local renders", value: `{{ printf "%s-%s" .locals.name .vars.stage }}`, in: in, want: "acme-dev"},
		{name: "index over locals renders", value: `{{ index .locals "name" }}-{{ .vars.stage }}`, in: in, want: "acme-dev"},
		{name: "root context access to locals renders", value: "{{ $.locals.name }}-{{ .vars.stage }}", in: in, want: "acme-dev"},
		{
			name:  "repeated reference to an unchanged local stays when another local differs",
			value: "{{ .locals.name }}-{{ .locals.name }}-{{ .vars.stage }}",
			in: &manifestLocalsInput{
				relativeFilePath: "deploy/dev.yaml", filePath: "deploy/dev.yaml", delims: delimiters.Default(),
				context: map[string]any{
					"locals": map[string]any{"name": "same", "unused": "root"},
					"vars":   map[string]any{"stage": "dev"},
				},
			},
			context: map[string]any{
				"locals": map[string]any{"name": "same", "unused": "section"},
				"vars":   map[string]any{"stage": "dev"},
			},
			want: "{{ .locals.name }}-{{ .locals.name }}-{{ .vars.stage }}",
		},
		{
			name:  "quoted text that looks like a locals access stays",
			value: `{{ printf "x.locals.name-%s" .vars.stage }}`,
			in:    in,
			want:  `{{ printf "x.locals.name-%s" .vars.stage }}`,
		},
		{name: "variable access to locals renders", value: "{{ $scope := . }}{{ $scope.locals.name }}-{{ .vars.stage }}", in: in, want: "acme-dev"},
		{name: "root context access alone renders", value: "{{ $.locals.name }}", in: in, want: "acme"},
		{name: "variable access alone renders", value: "{{ $scope := . }}{{ $scope.locals.name }}", in: in, want: "acme"},
		{name: "variable access to another field alone stays", value: "{{ $.vars.stage }}", in: in, want: "{{ $.vars.stage }}"},
		{name: "a template function over a local renders", value: "{{ upper .locals.name }}", in: in, want: "ACME"},
		{name: "a template function over a local and another field renders", value: "{{ upper .locals.name }}-{{ .vars.stage }}", in: in, want: "ACME-dev"},
		{name: "index over locals with a variable name renders", value: `{{ $n := "name" }}{{ index .locals $n }}-{{ .vars.stage }}`, in: in, want: "acme-dev"},
		{name: "index over unchanged locals stays", value: `{{ index .locals "name" }}-{{ .vars.stage }}`, in: sameIn, want: `{{ index .locals "name" }}-{{ .vars.stage }}`},
		{name: "mixed template with unchanged locals stays", value: "{{ .locals.name }}-{{ .vars.stage }}", in: sameIn, want: "{{ .locals.name }}-{{ .vars.stage }}"},
		{name: "mixed template with a component field stays", value: "{{ .locals.name }}-{{ .atmos_component }}", in: in, want: "{{ .locals.name }}-{{ .atmos_component }}"},
		{name: "template without fields stays", value: `{{ "x" }}`, in: in, want: `{{ "x" }}`},
		{name: "invalid template stays", value: "{{ .locals.name }", in: in, want: "{{ .locals.name }"},
		{name: "failed render stays", value: "{{ .locals.missing }}-x", in: in, want: "{{ .locals.missing }}-x"},
		{
			name:  "custom delimiters render a compound expression with a scoped local",
			value: "[[ .locals.name ]]-[[ .vars.stage ]]",
			in:    &manifestLocalsInput{relativeFilePath: "deploy/dev.yaml", delims: custom, context: rootContext},
			want:  "acme-dev",
		},
		{
			name:  "custom delimiters leave unchanged locals alone",
			value: "[[ .locals.name ]]-[[ .vars.stage ]]",
			in:    &manifestLocalsInput{relativeFilePath: "deploy/dev.yaml", delims: custom, context: sameContext},
			want:  "[[ .locals.name ]]-[[ .vars.stage ]]",
		},
		{
			name:  "custom delimiters leave quoted text that looks like a locals access alone",
			value: `[[ printf "%s" ".locals.name" ]]`,
			in:    &manifestLocalsInput{relativeFilePath: "deploy/dev.yaml", delims: custom, context: rootContext},
			want:  `[[ printf "%s" ".locals.name" ]]`,
		},
		{
			name:  "custom delimiters render a template function over a scoped local",
			value: "[[ upper .locals.name ]]-[[ .vars.stage ]]",
			in:    &manifestLocalsInput{relativeFilePath: "deploy/dev.yaml", delims: custom, context: rootContext},
			want:  "ACME-dev",
		},
		{
			name:  "custom delimiters render root context access alone",
			value: "[[ $.locals.name ]]",
			in:    &manifestLocalsInput{relativeFilePath: "deploy/dev.yaml", delims: custom, context: rootContext},
			want:  "acme",
		},
		{
			name:  "custom delimiters without locals stay",
			value: "[[ .vars.stage ]]",
			in:    &manifestLocalsInput{relativeFilePath: "deploy/dev.yaml", delims: custom, context: rootContext},
			want:  "[[ .vars.stage ]]",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			scoped := context
			if tc.context != nil {
				scoped = tc.context
			}
			assert.Equal(t, tc.want, renderLocalsString(&schema.AtmosConfiguration{}, tc.in, tc.value, scoped))
		})
	}
}

func TestCloneLocalsContext(t *testing.T) {
	assert.Nil(t, cloneLocalsContext(nil))
	assert.Equal(t, map[string]any{}, fileWideLocals(nil))

	src := &LocalsContext{
		Global:             map[string]any{"a": map[string]any{"b": "c"}},
		Terraform:          map[string]any{"list": []any{"x"}},
		HasTerraformLocals: true,
	}
	cloned := cloneLocalsContext(src)
	require.NotNil(t, cloned)
	assert.True(t, cloned.HasTerraformLocals)
	assert.Nil(t, cloned.Helmfile)

	// Mutating the clone leaves the source unchanged.
	cloned.Global["a"].(map[string]any)["b"] = "changed"
	cloned.Terraform["list"].([]any)[0] = "changed"
	assert.Equal(t, "c", src.Global["a"].(map[string]any)["b"])
	assert.Equal(t, "x", src.Terraform["list"].([]any)[0])

	// Mutating the source leaves the clone unchanged.
	src.Global["new"] = true
	assert.NotContains(t, cloned.Global, "new")

	global := fileWideLocals(src)
	assert.Equal(t, src.Global, global)
	global["other"] = true
	assert.NotContains(t, src.Global, "other")
}

func TestRenderLocalsReferences_NestedValues(t *testing.T) {
	context := map[string]any{"locals": map[string]any{"name": "acme"}}
	in := &manifestLocalsInput{relativeFilePath: "deploy/dev.yaml", delims: delimiters.Default()}
	value := map[string]any{
		"list":   []any{"{{ .locals.name }}", 3, map[string]any{"nested": "{{ .locals.name }}-x"}},
		"number": 1,
	}

	got := renderLocalsReferences(&schema.AtmosConfiguration{}, in, value, context)

	assert.Equal(t, map[string]any{
		"list":   []any{"acme", 3, map[string]any{"nested": "acme-x"}},
		"number": 1,
	}, got)
}

func TestScopeManifestLocals_SkipsMalformedSections(t *testing.T) {
	yamlContent := "locals: {name: acme}\n"
	manifest := map[string]any{
		"locals":     map[string]any{"name": "acme"},
		"terraform":  "not-a-map",
		"components": map[string]any{"kubernetes": "not-a-map", "terraform": map[string]any{"app": "not-a-map"}},
	}
	in := &manifestLocalsInput{
		yamlContent: yamlContent, filePath: filepath.Join(t.TempDir(), "dev.yaml"), relativeFilePath: "dev.yaml",
		manifest: manifest, context: map[string]any{"locals": map[string]any{"name": "acme"}}, delims: delimiters.Default(),
	}

	require.NoError(t, scopeManifestLocals(&schema.AtmosConfiguration{}, in))
	assert.Equal(t, "not-a-map", manifest["terraform"])

	// A manifest without locals in its context, or without components, is left unchanged.
	in.context = map[string]any{}
	require.NoError(t, scopeManifestLocals(&schema.AtmosConfiguration{}, in))
	in.context = map[string]any{"locals": map[string]any{}}
	in.manifest = map[string]any{}
	require.NoError(t, scopeManifestLocals(&schema.AtmosConfiguration{}, in))
	require.Error(t, scopeManifestLocals(&schema.AtmosConfiguration{Edition: "not-a-date"}, in))
}
