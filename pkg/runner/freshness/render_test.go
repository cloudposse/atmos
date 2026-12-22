package freshness

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/hashfile"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// replaceRender is a RenderFunc that substitutes fixed template text, standing in for the host's
// template engine.
func replaceRender(replacements map[string]string) RenderFunc {
	return func(pattern string) (string, error) {
		for from, to := range replacements {
			pattern = strings.ReplaceAll(pattern, from, to)
		}
		return pattern, nil
	}
}

func TestPatternRenderer_RendersSourcesAndArtifactsWithoutMutatingInput(t *testing.T) {
	declared := StepDeclarations{
		Inputs:        &schema.Inputs{Sources: []string{"builds/{{ .Arguments.target }}/**", "static/*.txt"}},
		Artifacts:     &schema.Artifacts{Paths: []string{"out/{{ .Arguments.target }}.bin"}},
		Preconditions: &schema.Preconditions{Tools: []string{"go"}},
	}
	r := PatternRenderer{StepName: "build", Render: replaceRender(map[string]string{"{{ .Arguments.target }}": "api"})}

	got, err := r.Apply(declared)
	require.NoError(t, err)
	assert.Equal(t, []string{"builds/api/**", "static/*.txt"}, got.Inputs.Sources)
	assert.Equal(t, []string{"out/api.bin"}, got.Artifacts.Paths)
	assert.Same(t, declared.Preconditions, got.Preconditions)
	// The step's own declarations keep the template text, so the next run renders it again.
	assert.Equal(t, "builds/{{ .Arguments.target }}/**", declared.Inputs.Sources[0])
	assert.Equal(t, "out/{{ .Arguments.target }}.bin", declared.Artifacts.Paths[0])
}

func TestPatternRenderer_OnlyRendersPatternsWithTheOpeningDelimiter(t *testing.T) {
	calls := 0
	r := PatternRenderer{StepName: "s", Render: func(p string) (string, error) {
		calls++
		return p, nil
	}}
	got, err := r.Apply(StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"src/**/*.go", "{a,b}.txt"}}})
	require.NoError(t, err)
	assert.Equal(t, 0, calls)
	assert.Equal(t, []string{"src/**/*.go", "{a,b}.txt"}, got.Inputs.Sources)
}

func TestPatternRenderer_NilDeclarationsStayNil(t *testing.T) {
	got, err := PatternRenderer{StepName: "s"}.Apply(StepDeclarations{})
	require.NoError(t, err)
	assert.Nil(t, got.Inputs)
	assert.Nil(t, got.Artifacts)
}

func TestPatternRenderer_RenderErrorNamesStepFieldAndPattern(t *testing.T) {
	r := PatternRenderer{StepName: "build", Render: func(string) (string, error) {
		return "", errUtils.ErrTemplateEvaluation
	}}
	_, err := r.Apply(StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out/{{ .bad }}"}}})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessPathTemplate)
	assert.ErrorIs(t, err, errUtils.ErrTemplateEvaluation)
	assert.Contains(t, err.Error(), `step "build"`)
	assert.Contains(t, err.Error(), FieldArtifactsPaths)
	assert.Contains(t, err.Error(), `"out/{{ .bad }}"`)
}

func TestPatternRenderer_LeftoverDelimiterFails(t *testing.T) {
	// Nil Render models a host that already rendered the step: template text left in a pattern
	// must fail instead of being globbed literally.
	_, err := PatternRenderer{StepName: "hook-step"}.Apply(StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .x }}/*.go"}}})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessPathTemplate)
	assert.Contains(t, err.Error(), FieldInputsSources)
	assert.Contains(t, err.Error(), `step "hook-step"`)

	// A render that produces template text again fails the same way.
	r := PatternRenderer{StepName: "s", Render: func(p string) (string, error) { return p, nil }}
	_, err = r.Apply(StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .x }}"}}})
	assert.ErrorIs(t, err, errUtils.ErrFreshnessPathTemplate)
}

func TestPatternRenderer_UsesConfiguredDelimiters(t *testing.T) {
	delims := delimiters.Delimiters{Left: "[[", Right: "]]"}
	r := PatternRenderer{StepName: "s", Delimiters: delims, Render: replaceRender(map[string]string{"[[ .t ]]": "api"})}
	got, err := r.Apply(StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"[[ .t ]]/*.go", "{{ literal }}"}}})
	require.NoError(t, err)
	// "{{" is plain text under the "[[ ]]" pair, so it is kept as written.
	assert.Equal(t, []string{"api/*.go", "{{ literal }}"}, got.Inputs.Sources)

	_, err = PatternRenderer{StepName: "s", Delimiters: delims}.Apply(StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"[[ .t ]]"}}})
	assert.ErrorIs(t, err, errUtils.ErrFreshnessPathTemplate)
}

func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	previous := log.GetLevel()
	log.SetLevel(log.WarnLevel)
	t.Cleanup(func() { log.SetLevel(previous) })
	return &buf
}

func TestCompute_ZeroMatchSourcesRunTheStepAndWarn(t *testing.T) {
	tmpDir := t.TempDir()
	artifact := filepath.Join(tmpDir, "app")
	require.NoError(t, os.WriteFile(artifact, []byte("bin"), 0o644))
	checker := NewChecker(WithGlobber(fakeGlobber{matches: map[string][]string{"app": {artifact}}}), WithStateStore(newFakeStateStore()))
	inputs := &schema.Inputs{Sources: []string{"missing/*.go"}}
	artifacts := &schema.Artifacts{Paths: []string{"app"}}

	for _, tc := range []struct {
		name string
		when schema.Condition
	}{
		{name: "checksum", when: checksumChangedCondition(t)},
		{name: "timestamp", when: timestampChangedCondition(t)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureWarnings(t)
			require.NoError(t, checker.RecordSuccess(inputs, tmpDir, tmpDir, "cmd:x", "build"))
			facts, err := computeFor(checker, tc.when, inputs, artifacts, nil, tmpDir, tmpDir, "cmd:x", "build")
			require.NoError(t, err)
			assert.True(t, facts.ChecksumChanged, "a sources checksum over zero files must not skip the step")
			assert.True(t, facts.TimestampChanged)
			assert.Contains(t, buf.String(), "match no files")
			assert.Contains(t, buf.String(), "build")
			assert.Contains(t, buf.String(), "missing/*.go")
		})
	}
}

func TestCompute_MatchingSourcesDoNotWarn(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.go")
	require.NoError(t, os.WriteFile(src, []byte("package main"), 0o644))
	checker := NewChecker(WithGlobber(fakeGlobber{matches: map[string][]string{"*.go": {src}}}), WithStateStore(newFakeStateStore()))
	inputs := &schema.Inputs{Sources: []string{"*.go"}}
	buf := captureWarnings(t)

	require.NoError(t, checker.RecordSuccess(inputs, tmpDir, tmpDir, "cmd:x", "build"))
	facts, err := computeFor(checker, checksumChangedCondition(t), inputs, nil, nil, tmpDir, tmpDir, "cmd:x", "build")
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged)
	assert.Empty(t, buf.String())
}

func TestCompute_ArtifactsOnlyStepIsNotAffectedByZeroMatchBackstop(t *testing.T) {
	tmpDir := t.TempDir()
	artifact := filepath.Join(tmpDir, "app")
	require.NoError(t, os.WriteFile(artifact, []byte("bin"), 0o644))
	checker := NewChecker(WithGlobber(fakeGlobber{matches: map[string][]string{"app": {artifact}}}), WithStateStore(newFakeStateStore()))
	artifacts := &schema.Artifacts{Paths: []string{"app"}}
	buf := captureWarnings(t)

	require.NoError(t, checker.RecordSuccess(nil, tmpDir, tmpDir, "cmd:x", "gen"))
	facts, err := computeFor(checker, checksumChangedCondition(t), nil, artifacts, nil, tmpDir, tmpDir, "cmd:x", "gen")
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "an artifacts-only step still skips once its artifacts exist")
	assert.Empty(t, buf.String())
}

func TestRecordSuccess_KeysStateByRenderedPatterns(t *testing.T) {
	tmpDir := t.TempDir()
	api := filepath.Join(tmpDir, "api.go")
	web := filepath.Join(tmpDir, "web.go")
	require.NoError(t, os.WriteFile(api, []byte("api"), 0o644))
	require.NoError(t, os.WriteFile(web, []byte("web"), 0o644))
	checker := NewChecker(
		WithGlobber(fakeGlobber{matches: map[string][]string{"api.go": {api}, "web.go": {web}}}),
		WithStateStore(newFakeStateStore()),
	)
	raw := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .t }}.go"}}}
	render := func(target string) StepDeclarations {
		got, err := PatternRenderer{StepName: "build", Render: replaceRender(map[string]string{"{{ .t }}": target})}.Apply(raw)
		require.NoError(t, err)
		return got
	}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}
	when := checksumChangedCondition(t)

	apiDecl := render("api")
	require.NoError(t, checker.RecordSuccess(apiDecl.Inputs, tmpDir, tmpDir, id.Scope, id.StepName))
	facts, err := checker.Compute(when, apiDecl, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "the recorded state must match the rendered patterns the check uses")

	// Selecting another target is a different state key, so its first run executes.
	webDecl := render("web")
	facts, err = checker.Compute(when, webDecl, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged)

	// Recording web's success keeps api's record: with no file edited, both targets are unchanged.
	require.NoError(t, checker.RecordSuccess(webDecl.Inputs, tmpDir, tmpDir, id.Scope, id.StepName))
	facts, err = checker.Compute(when, webDecl, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "web reads back its own record")
	facts, err = checker.Compute(when, apiDecl, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "saving web's record must not overwrite api's")
}

func TestChecker_SharedArtifactRewrittenByAnotherTargetReruns(t *testing.T) {
	tmpDir := t.TempDir()
	api := filepath.Join(tmpDir, "api.txt")
	web := filepath.Join(tmpDir, "web.txt")
	out := filepath.Join(tmpDir, "out.txt")
	require.NoError(t, os.WriteFile(api, []byte("api"), 0o644))
	require.NoError(t, os.WriteFile(web, []byte("web"), 0o644))
	checker := NewChecker(
		WithGlobber(fakeGlobber{matches: map[string][]string{"api.txt": {api}, "web.txt": {web}, "out.txt": {out}}}),
		WithStateStore(newFakeStateStore()),
	)
	raw := StepDeclarations{
		Inputs:    &schema.Inputs{Sources: []string{"{{ .t }}.txt"}},
		Artifacts: &schema.Artifacts{Paths: []string{"out.txt"}},
	}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}
	when := checksumChangedCondition(t)
	// run renders the step for target, writes the artifact the way the step would, and records
	// its success.
	run := func(target string) StepDeclarations {
		decl, err := PatternRenderer{StepName: "build", Render: replaceRender(map[string]string{"{{ .t }}": target})}.Apply(raw)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(out, []byte("built "+target), 0o644))
		require.NoError(t, checker.RecordStepSuccess(decl, id))
		return decl
	}

	apiDecl := run("api")
	facts, err := checker.Compute(when, apiDecl, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "api is up to date right after it ran")

	run("web")
	facts, err = checker.Compute(when, apiDecl, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "out.txt now holds web's output, so api must run again")

	run("api")
	facts, err = checker.Compute(when, apiDecl, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "api's own output is back, so it skips again")
}

func TestChecker_RecordWithoutArtifactsHashKeepsSourcesOnlyCheck(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "src.txt")
	out := filepath.Join(tmpDir, "out.txt")
	require.NoError(t, os.WriteFile(src, []byte("src"), 0o644))
	require.NoError(t, os.WriteFile(out, []byte("one"), 0o644))
	checker := NewChecker(
		WithGlobber(fakeGlobber{matches: map[string][]string{"src.txt": {src}, "out.txt": {out}}}),
		WithStateStore(newFakeStateStore()),
	)
	decl := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"src.txt"}}, Artifacts: &schema.Artifacts{Paths: []string{"out.txt"}}}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}

	// A record saved without artifacts (for example by an earlier Atmos) compares sources only.
	require.NoError(t, checker.RecordSuccess(decl.Inputs, tmpDir, tmpDir, id.Scope, id.StepName))
	require.NoError(t, os.WriteFile(out, []byte("two"), 0o644))
	facts, err := checker.Compute(checksumChangedCondition(t), decl, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged)

	// A sources change runs the step, and its success saves the artifacts hash.
	require.NoError(t, os.WriteFile(src, []byte("src2"), 0o644))
	facts, err = checker.Compute(checksumChangedCondition(t), decl, id)
	require.NoError(t, err)
	require.True(t, facts.ChecksumChanged)
	require.NoError(t, checker.RecordStepSuccess(decl, id))

	// From then on a rewritten artifact is detected.
	require.NoError(t, os.WriteFile(out, []byte("three"), 0o644))
	facts, err = checker.Compute(checksumChangedCondition(t), decl, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "the migrated record compares artifacts")
}

func TestDefaultGlobber_SeesFilesReplacedAfterAnEarlierGlob(t *testing.T) {
	tmpDir := t.TempDir()
	outDir := filepath.Join(tmpDir, "out")
	require.NoError(t, os.MkdirAll(outDir, 0o755))
	first := filepath.Join(outDir, "a.txt")
	require.NoError(t, os.WriteFile(first, []byte("a"), 0o644))

	g := NewGlobber()
	matches, err := g.Glob(tmpDir, "out/*.txt")
	require.NoError(t, err)
	require.Equal(t, []string{first}, matches)

	// The step replaces a.txt with b.txt. The next glob must return b.txt, not the earlier list.
	require.NoError(t, os.Remove(first))
	second := filepath.Join(outDir, "b.txt")
	require.NoError(t, os.WriteFile(second, []byte("b"), 0o644))
	matches, err = g.Glob(tmpDir, "out/*.txt")
	require.NoError(t, err)
	assert.Equal(t, []string{second}, matches)
}

func TestChecker_RecordStepSuccessHashesReplacedArtifacts(t *testing.T) {
	tmpDir := t.TempDir()
	outDir := filepath.Join(tmpDir, "out")
	require.NoError(t, os.MkdirAll(outDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "src.txt"), []byte("src"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(outDir, "a.txt"), []byte("a"), 0o644))
	checker := NewChecker(WithStateStore(newFakeStateStore()))
	decl := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"src.txt"}}, Artifacts: &schema.Artifacts{Paths: []string{"out/*.txt"}}}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}

	// The pre-run check sees a.txt; the step then replaces it with b.txt.
	_, err := checker.Compute(checksumChangedCondition(t), decl, id)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(outDir, "a.txt")))
	second := filepath.Join(outDir, "b.txt")
	require.NoError(t, os.WriteFile(second, []byte("b"), 0o644))
	require.NoError(t, checker.RecordStepSuccess(decl, id))

	facts, err := checker.Compute(checksumChangedCondition(t), decl, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "the record hashes b.txt, the file the step produced")

	// An edit to b.txt is detected.
	require.NoError(t, os.WriteFile(second, []byte("edited"), 0o644))
	facts, err = checker.Compute(checksumChangedCondition(t), decl, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "an edit to the replaced artifact runs the step")
}

func TestUnresolvedEnvKeys(t *testing.T) {
	text := "a/" + UnresolvedEnvValue("REGION") + "/" + UnresolvedEnvValue("ACCOUNT") + "/" + UnresolvedEnvValue("REGION")
	assert.Equal(t, []string{"ACCOUNT", "REGION"}, UnresolvedEnvKeys(text), "keys are sorted and distinct")
	assert.Empty(t, UnresolvedEnvKeys("plain/path/**"))
	assert.Empty(t, UnresolvedEnvKeys("atmos-freshness-unresolved:REGION"), "the text without its NUL bytes is not a placeholder")
}

func TestPatternRenderer_UnresolvedEnvValueFailsNamingKey(t *testing.T) {
	cause := errors.New("map has no entry for key \"ComponentConfig\"")
	renderer := PatternRenderer{
		StepName:   "build",
		Render:     replaceRender(map[string]string{"{{ .env.REGION }}": UnresolvedEnvValue("REGION")}),
		Unresolved: map[string]error{"REGION": cause},
	}
	_, err := renderer.Apply(StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"{{ .env.REGION }}/**"}}})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.ErrorIs(t, err, cause, "the reason the value is unresolved is kept")
	assert.Contains(t, err.Error(), `"REGION"`)
}

func TestPatternRenderer_UnresolvedEnvValueInArtifactsFails(t *testing.T) {
	renderer := PatternRenderer{
		StepName: "build",
		Render:   replaceRender(map[string]string{"{{ .env.OUT }}": "bin/" + UnresolvedEnvValue("OUT")}),
	}
	_, err := renderer.Apply(StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"{{ .env.OUT }}"}}})
	assert.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), `"OUT"`)
	assert.Contains(t, err.Error(), FieldArtifactsPaths)
}

func TestTemplatedPatterns(t *testing.T) {
	declared := StepDeclarations{
		Inputs:    &schema.Inputs{Sources: []string{"src/**", "{{ .env.A }}/**"}},
		Artifacts: &schema.Artifacts{Paths: []string{"bin/app", "[[ .flags.x ]]"}},
	}
	assert.Equal(t, []string{"{{ .env.A }}/**"}, TemplatedPatterns(declared, delimiters.Delimiters{}))
	assert.Equal(t, []string{"[[ .flags.x ]]"}, TemplatedPatterns(declared, delimiters.Delimiters{Left: "[[", Right: "]]"}))
	assert.Empty(t, TemplatedPatterns(StepDeclarations{}, delimiters.Delimiters{}))
}

func TestEnvReads(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		keys    []string
		dynamic bool
	}{
		{"field", "{{ .env.REGION }}/**", []string{"REGION"}, false},
		{"Env alias", "{{ .Env.REGION }}", []string{"REGION"}, false},
		{"root variable", "{{ $.env.REGION }}", []string{"REGION"}, false},
		{"condition only", `{{ if eq .env.REGION "us-east-1" }}east{{ else }}west{{ end }}/**`, []string{"REGION"}, false},
		{"index env", `{{ index .env "REGION" }}`, []string{"REGION"}, false},
		{"index root", `{{ index . "env" "REGION" }}`, []string{"REGION"}, false},
		{"chain", `{{ (index . "env").REGION }}`, []string{"REGION"}, false},
		{"with root keeps dot", "{{ with . }}{{ .env.A }}{{ end }}", []string{"A"}, false},
		{"several keys sorted", "{{ .env.B }}{{ .env.A }}{{ .env.B }}", []string{"A", "B"}, false},
		{"no env", "{{ .Arguments.target }}/{{ .flags.x }}", nil, false},
		{"range element dot is not root", "{{ range .flags.list }}{{ .env }}{{ end }}", nil, false},
		{"computed key", "{{ index .env .flags.key }}", nil, true},
		{"keys after a computed key", `{{ index (list (dict "us-east-1" true)) 0 .env.REGION }}`, []string{"REGION"}, false},
		{"range env", "{{ range $k, $v := .env }}{{ $v }}{{ end }}", nil, true},
		{"with env", "{{ with .env }}{{ .REGION }}{{ end }}", nil, true},
		{"env variable", "{{ $e := .env }}{{ $e.REGION }}", nil, true},
		{"root variable alias", "{{ $r := . }}{{ $r.env.REGION }}", nil, true},
		{"env to function", "{{ toJson .env }}", nil, true},
		{"root to function", `{{ get . "env" }}`, nil, true},
		{"env piped", "{{ .env | toJson }}", nil, true},
		{"printed env", "{{ .env }}", nil, true},
		{"template call with root", `{{ define "x" }}{{ .env.A }}{{ end }}{{ template "x" . }}`, []string{"A"}, true},
		{"template call with other data", `{{ define "x" }}{{ .env.A }}{{ end }}{{ template "x" "s" }}`, []string{"A"}, false},
		{"template call with the env map", `{{ define "x" }}{{ .A }}{{ end }}{{ template "x" .env }}`, nil, true},
		{"nested template calls", `{{ define "y" }}{{ .env.B }}{{ end }}{{ define "x" }}{{ template "y" "s" }}{{ end }}{{ template "x" "s" }}`, []string{"B"}, false},
		{"recursive template call", `{{ define "x" }}{{ if .env.A }}{{ template "x" "s" }}{{ end }}{{ end }}{{ template "x" "s" }}`, []string{"A"}, false},
		{"uncalled definition", `{{ define "unused" }}{{ .env.REGION }}{{ end }}out/*.txt`, nil, false},
		{"definition named like the analysis default", `{{ define "freshness" }}unused{{ end }}{{ if eq .env.REGION "east" }}east{{ else }}west{{ end }}/*.txt`, []string{"REGION"}, false},
		{"definition replacing an empty root", `{{ define "step-pass-1" }}{{ .env.BUILD_DIR }}{{ end }}`, []string{"BUILD_DIR"}, false},
		{"tpl renders with the root data", `{{ tpl "{{ .env.REGION }}" }}/*.txt`, nil, true},
		{"tpl piped", `{{ "{{ .env.REGION }}" | tpl }}/*.txt`, nil, true},
		{"tmpl namespace", `{{ tmpl.Inline "{{ .env.REGION }}" }}/*.txt`, nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			keys, dynamic, err := EnvReads("step-pass-1", tc.text, delimiters.Default())
			require.NoError(t, err)
			assert.Equal(t, tc.keys, keys)
			assert.Equal(t, tc.dynamic, dynamic)
		})
	}
}

func TestEnvReadsCustomDelimitersAndParseError(t *testing.T) {
	keys, dynamic, err := EnvReads("step-pass-1", "[[ .env.A ]]/{{ .env.B }}", delimiters.Delimiters{Left: "[[", Right: "]]"})
	require.NoError(t, err)
	assert.Equal(t, []string{"A"}, keys)
	assert.False(t, dynamic)

	_, _, err = EnvReads("step-pass-1", "{{ .env.A ", delimiters.Default())
	require.Error(t, err)

	// A definition that reuses the name the renderer executes fails there, so it fails here too.
	_, _, err = EnvReads("step-pass-1", `{{ define "step-pass-1" }}x{{ end }}{{ .env.A }}`, delimiters.Default())
	require.Error(t, err)
}

func TestPatternRendererUnresolvedReadsFailsBeforeRendering(t *testing.T) {
	rendered := false
	renderer := PatternRenderer{
		StepName: "build",
		Render: func(pattern string) (string, error) {
			rendered = true
			return "west/**", nil
		},
		Unresolved:      map[string]error{"REGION": errors.New("needs component configuration")},
		UnresolvedReads: func(string) []string { return []string{"REGION"} },
	}
	_, err := renderer.Apply(StepDeclarations{Inputs: &schema.Inputs{Sources: []string{`{{ if eq .env.REGION "x" }}east{{ else }}west{{ end }}/**`}}})
	require.ErrorIs(t, err, errUtils.ErrFreshnessEnvResolve)
	assert.Contains(t, err.Error(), "needs component configuration")
	assert.False(t, rendered, "a pattern that reads an unresolved key is not rendered")
}

func TestChecker_DeletedArtifactMigratesRecordWithoutArtifactsHash(t *testing.T) {
	tmpDir := t.TempDir()
	out := filepath.Join(tmpDir, "out.txt")
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "src.txt"), []byte("src"), 0o644))
	require.NoError(t, os.WriteFile(out, []byte("one"), 0o644))
	checker := NewChecker(WithGlobber(NewGlobber()), WithStateStore(newFakeStateStore()))
	decl := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"src.txt"}}, Artifacts: &schema.Artifacts{Paths: []string{"out.txt"}}}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}
	require.NoError(t, checker.RecordSuccess(decl.Inputs, tmpDir, tmpDir, id.Scope, id.StepName))

	// Deleting the artifact runs the step without a sources change, and its success saves the artifacts hash.
	require.NoError(t, os.Remove(out))
	facts, err := checker.Compute(checksumChangedCondition(t), decl, id)
	require.NoError(t, err)
	require.True(t, facts.ChecksumChanged, "a missing artifact runs the step")
	require.NoError(t, os.WriteFile(out, []byte("two"), 0o644))
	require.NoError(t, checker.RecordStepSuccess(decl, id))

	facts, err = checker.Compute(checksumChangedCondition(t), decl, id)
	require.NoError(t, err)
	require.False(t, facts.ChecksumChanged, "the step's own output is up to date")

	require.NoError(t, os.WriteFile(out, []byte("three"), 0o644))
	facts, err = checker.Compute(checksumChangedCondition(t), decl, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "the migrated record compares artifacts")
}

// TestChecker_TargetsInSourcesKeepSeparateRecords runs two targets in turn. Targets whose rendered
// sources are the same share one record and rerun each time; a target in the sources keeps its own.
func TestChecker_TargetsInSourcesKeepSeparateRecords(t *testing.T) {
	tests := []struct {
		name        string
		sources     func(target string) []string
		wantChanged bool
	}{
		{name: "shared sources share one record", sources: func(string) []string { return []string{"src/*.txt"} }, wantChanged: true},
		{name: "target in sources gets its own record", sources: func(target string) []string { return []string{"src/*.txt", "configs/" + target + ".yaml"} }, wantChanged: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			for _, dir := range []string{"src", "configs", "bin"} {
				require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, dir), 0o755))
			}
			require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "src", "main.txt"), []byte("src"), 0o644))
			checker := NewChecker(WithGlobber(NewGlobber()), WithStateStore(newFakeStateStore()))
			run := func(target string) bool {
				decl := StepDeclarations{Inputs: &schema.Inputs{Sources: tt.sources(target)}, Artifacts: &schema.Artifacts{Paths: []string{"bin/" + target}}}
				id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "compile"}
				require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "configs", target+".yaml"), []byte(target), 0o644))
				facts, err := checker.Compute(checksumChangedCondition(t), decl, id)
				require.NoError(t, err)
				changed := facts.ChecksumChanged
				if changed {
					require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bin", target), []byte(target), 0o644))
					require.NoError(t, checker.RecordStepSuccess(decl, id))
				}
				return changed
			}
			require.True(t, run("api"))
			require.True(t, run("web"))
			assert.Equal(t, tt.wantChanged, run("api"), "third run, for api again")
			assert.Equal(t, tt.wantChanged, run("web"), "fourth run, for web again")
		})
	}
}

func TestChecker_VanishedArtifactMatchIsMissingNotPartialDigest(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.go")
	out := filepath.Join(tmpDir, "out.bin")
	// The glob reports a match whose target no longer exists, as a link to a removed file does.
	gone := filepath.Join(tmpDir, "gone.bin")
	require.NoError(t, os.WriteFile(src, []byte("src"), 0o644))
	require.NoError(t, os.WriteFile(out, []byte("out"), 0o644))
	matches := map[string][]string{"main.go": {src}, "*.bin": {out, gone}}
	checker := NewChecker(WithGlobber(fakeGlobber{matches: matches}), WithStateStore(newFakeStateStore()))
	declared := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"main.go"}}, Artifacts: &schema.Artifacts{Paths: []string{"*.bin"}}}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}

	err := checker.RecordStepSuccess(declared, id)
	require.ErrorIs(t, err, errUtils.ErrFreshnessArtifactMissing, "no digest of the remaining files is saved")

	facts, err := checker.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "with no record saved, the step runs")
}

func TestChecker_VanishedArtifactAfterRecordRunsTheStep(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.go")
	out := filepath.Join(tmpDir, "out.bin")
	extra := filepath.Join(tmpDir, "extra.bin")
	require.NoError(t, os.WriteFile(src, []byte("src"), 0o644))
	require.NoError(t, os.WriteFile(out, []byte("out"), 0o644))
	require.NoError(t, os.WriteFile(extra, []byte("extra"), 0o644))
	matches := map[string][]string{"main.go": {src}, "*.bin": {out, extra}}
	checker := NewChecker(WithGlobber(fakeGlobber{matches: matches}), WithStateStore(newFakeStateStore()))
	declared := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"main.go"}}, Artifacts: &schema.Artifacts{Paths: []string{"*.bin"}}}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}
	when := checksumChangedCondition(t)

	require.NoError(t, checker.RecordStepSuccess(declared, id))
	facts, err := checker.Compute(when, declared, id)
	require.NoError(t, err)
	require.False(t, facts.ChecksumChanged, "precondition: the recorded artifacts are unchanged")

	// The glob still reports extra.bin, but it disappeared before it could be hashed.
	require.NoError(t, os.Remove(extra))
	facts, err = checker.Compute(when, declared, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "an artifact that disappeared is missing, not a smaller digest")
}

func TestChecker_UninspectableArtifactMatchReturnsError(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.go")
	require.NoError(t, os.WriteFile(src, []byte("src"), 0o644))
	// A NUL byte makes os.Stat fail with an error other than "does not exist" on every platform.
	bad := filepath.Join(tmpDir, "bad") + "\x00.bin"
	matches := map[string][]string{"main.go": {src}, "*.bin": {bad}}
	checker := NewChecker(WithGlobber(fakeGlobber{matches: matches}), WithStateStore(newFakeStateStore()))
	declared := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"main.go"}}, Artifacts: &schema.Artifacts{Paths: []string{"*.bin"}}}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}

	err := checker.RecordStepSuccess(declared, id)
	require.ErrorIs(t, err, errUtils.ErrFreshnessArtifactInspect)
	assert.NotErrorIs(t, err, errUtils.ErrFreshnessArtifactMissing)
}

// removingHasher hashes with the default hasher, but once armed it first removes target when a call
// includes it, as another process deleting the artifact between the stat and the open would.
type removingHasher struct {
	target string
	armed  bool
}

func (h *removingHasher) hash(paths []string) (string, error) {
	for _, p := range paths {
		if h.armed && p == h.target {
			if err := os.Remove(p); err != nil {
				return "", err
			}
		}
	}
	return hashfile.HashFiles(paths)
}

func TestChecker_ArtifactRemovedBeforeHasherOpensRunsTheStep(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.go")
	out := filepath.Join(tmpDir, "out.bin")
	extra := filepath.Join(tmpDir, "extra.bin")
	require.NoError(t, os.WriteFile(src, []byte("src"), 0o644))
	require.NoError(t, os.WriteFile(out, []byte("out"), 0o644))
	require.NoError(t, os.WriteFile(extra, []byte("extra"), 0o644))
	hasher := &removingHasher{target: extra}
	matches := map[string][]string{"main.go": {src}, "*.bin": {out, extra}}
	checker := NewChecker(WithGlobber(fakeGlobber{matches: matches}), WithStateStore(newFakeStateStore()), WithHasher(hasher.hash))
	declared := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"main.go"}}, Artifacts: &schema.Artifacts{Paths: []string{"*.bin"}}}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}
	when := checksumChangedCondition(t)

	require.NoError(t, checker.RecordStepSuccess(declared, id))
	facts, err := checker.Compute(when, declared, id)
	require.NoError(t, err)
	require.False(t, facts.ChecksumChanged, "precondition: the recorded artifacts are unchanged")

	// extra.bin passes the stat, then disappears before the hasher opens it.
	hasher.armed = true
	facts, err = checker.Compute(when, declared, id)
	require.NoError(t, err, "a missing artifact rebuilds instead of failing the run")
	assert.True(t, facts.ChecksumChanged, "an artifact removed before the hasher opened it is missing")
	assert.NoFileExists(t, extra, "precondition: the hasher removed the artifact")
}

func TestChecker_ArtifactHasherReadFailureIsNotMissing(t *testing.T) {
	tmpDir := t.TempDir()
	src := filepath.Join(tmpDir, "main.go")
	out := filepath.Join(tmpDir, "out.bin")
	require.NoError(t, os.WriteFile(src, []byte("src"), 0o644))
	require.NoError(t, os.WriteFile(out, []byte("out"), 0o644))
	failing := false
	hasher := func(paths []string) (string, error) {
		if failing && len(paths) == 1 && paths[0] == out {
			return "", errors.Join(errUtils.ErrReadFile, os.ErrPermission)
		}
		return hashfile.HashFiles(paths)
	}
	matches := map[string][]string{"main.go": {src}, "*.bin": {out}}
	checker := NewChecker(WithGlobber(fakeGlobber{matches: matches}), WithStateStore(newFakeStateStore()), WithHasher(hasher))
	declared := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"main.go"}}, Artifacts: &schema.Artifacts{Paths: []string{"*.bin"}}}
	id := StepIdentity{BaseDir: tmpDir, StateDir: tmpDir, Scope: "cmd:x", StepName: "build"}

	require.NoError(t, checker.RecordStepSuccess(declared, id))
	failing = true
	_, err := checker.Compute(checksumChangedCondition(t), declared, id)
	require.ErrorIs(t, err, errUtils.ErrReadFile, "other read failures still stop the run")
	assert.NotErrorIs(t, err, errUtils.ErrFreshnessArtifactMissing)
}

func TestPlanRender(t *testing.T) {
	readsFacts := schema.MustCondition("!cel checksum.changed")
	ignoresFacts := schema.MustCondition("!cel false")
	inputs := StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"src/**"}}}

	assert.Equal(t, RenderNever, PlanRender(readsFacts, StepDeclarations{}), "a step without declarations never renders them")
	assert.Equal(t, RenderBeforeWhen, PlanRender(readsFacts, inputs), "a condition on facts needs them first")
	assert.Equal(t, RenderBeforeWhen, PlanRender(EffectiveWhen(schema.Condition{}, inputs), inputs), "the implicit condition reads the checksum")
	assert.Equal(t, RenderAfterWhen, PlanRender(ignoresFacts, inputs), "a condition that ignores facts is evaluated first")
	assert.Equal(t, RenderAfterWhen, PlanRender(ignoresFacts, StepDeclarations{Preconditions: &schema.Preconditions{}}))
}
