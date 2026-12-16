package stack

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/stack/adoption"
)

// Each form consumes only its own answers, including across the pre-write review.
func guideAnswers(t *testing.T, answers ...string) {
	t.Helper()
	old := runCreationForm
	runCreationForm = func(ctx context.Context, f *huh.Form) error {
		require.NotEmpty(t, answers, "unexpected prompt")
		input := answers[0]
		answers = answers[1:]
		if input == "ESC" {
			return huh.ErrUserAborted
		}
		return f.WithAccessible(true).WithInput(iotest.OneByteReader(strings.NewReader(input + "\n"))).WithOutput(io.Discard).RunWithContext(ctx)
	}
	t.Cleanup(func() { runCreationForm = old; require.Empty(t, answers) })
}

func guideCommand(t *testing.T, flags ...string) *cobra.Command {
	t.Helper()
	cmd := newStackAddCommand()
	cmd.SetContext(t.Context())
	require.NoError(t, cmd.ParseFlags(flags))
	return cmd
}

func TestGuideFreshPackerAndCorrectSavedOrder(t *testing.T) {
	r := localRegistration(t, "packer")
	t.Chdir(r.Project)
	r.Interactive = true
	r.Stack = "dev"
	out := new(bytes.Buffer)
	r.Output = out
	for _, p := range []string{"common.pkrvars.hcl", "dev.pkrvars.hcl", "image.auto.pkrvars.hcl"} {
		writeAdoptionFile(t, filepath.Join(r.Dir, p), "x = 2")
	}
	guideAnswers(t, "1", "sandbox", "blue", "3", "2", "y")
	require.NoError(t, guideStackAdd(guideCommand(t), &r, r.Project, nil))
	require.Contains(t, out.String(), "Loaded automatically: image.auto.pkrvars.hcl")
	require.Contains(t, out.String(), "--var-file dev.pkrvars.hcl --var-file common.pkrvars.hcl")
	require.FileExists(t, filepath.Join(r.Project, "stacks", "sandbox.yaml"))
	r.Config = localConfig(&r)
	t.Run("restore and replace references after source removal", func(t *testing.T) {
		require.NoError(t, os.Remove(filepath.Join(r.Dir, "dev.pkrvars.hcl")))
		r.VarFiles = nil
		r.DryRun = false
		guideAnswers(t, "2", "2", "y")
		require.NoError(t, guideStackAdd(guideCommand(t, "-s", "sandbox", "--name", "blue"), &r, r.Project, []string{r.Dir}))
		content, err := os.ReadFile(filepath.Join(r.Project, "stacks", "sandbox.yaml"))
		require.NoError(t, err)
		require.Contains(t, string(content), "common.pkrvars.hcl")
		require.NotContains(t, string(content), "dev.pkrvars.hcl")
	})
}

func TestGuideHelmDefaultsAndCancellation(t *testing.T) {
	t.Setenv("HELM_NAMESPACE", "team-preview")
	for _, end := range []string{"y", "n", "ESC"} {
		t.Run(end, func(t *testing.T) {
			r := localRegistration(t, "helm")
			r.Interactive = true
			t.Chdir(r.Project)
			guideAnswers(t, "", "", "", "", end)
			err := guideStackAdd(guideCommand(t), &r, r.Project, []string{r.Dir})
			if end != "y" {
				require.ErrorIs(t, err, errUtils.ErrUserAborted)
				require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
				return
			}
			require.NoError(t, err)
			saved, readErr := os.ReadFile(filepath.Join(r.Project, "stacks", "dev.yaml"))
			require.NoError(t, readErr)
			require.Contains(t, string(saved), "namespace: team-preview")
		})
	}
}

func TestGuideMissingPathAndManualPath(t *testing.T) {
	root := t.TempDir()
	r := adoption.Registration{Adapters: stackAdapters()}
	_, err := adoptionPath(t.Context(), &r, root, nil)
	require.ErrorContains(t, err, "atmos stack add ./path")
	r.Interactive = true
	t.Run("empty repo", func(t *testing.T) {
		guideAnswers(t, "../another/chart")
		s, err := adoptionPath(t.Context(), &r, root, nil)
		require.NoError(t, err)
		require.Equal(t, "../another/chart", s)
	})
	writeAdoptionFile(t, filepath.Join(root, "dev", "main.tf"), "")
	writeAdoptionFile(t, filepath.Join(root, "prod", "main.tf"), "")
	for _, tc := range []struct{ pick, want string }{{"2", "prod"}, {"3", "manual"}, {"ESC", ""}} {
		t.Run(tc.pick, func(t *testing.T) {
			inputs := []string{tc.pick}
			if tc.want == "manual" {
				inputs = append(inputs, "manual")
			}
			guideAnswers(t, inputs...)
			result, err := adoptionPath(t.Context(), &r, root, nil)
			if tc.pick == "ESC" {
				require.ErrorIs(t, err, errUtils.ErrUserAborted)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, result)
		})
	}
}

func TestGuideNoDuplicatePrompts(t *testing.T) {
	r := localRegistration(t, "packer")
	t.Chdir(r.Project)
	r.Name = "configured"
	r.Interactive = true
	r.DryRun = true
	writeAdoptionFile(t, filepath.Join(r.Dir, "dev.pkrvars.hcl"), "x=1")
	r.VarFiles = []string{"dev.pkrvars.hcl"}
	cmd := guideCommand(t, "--name", "configured", "-s", "dev", "--var-file", "dev.pkrvars.hcl")
	guideAnswers(t)
	require.NoError(t, guideStackAdd(cmd, &r, r.Project, []string{r.Dir}))
	r.Interactive = false
	require.NoError(t, guideStackAdd(cmd, &r, r.Project, []string{r.Dir}))
	_, err := adoptionPath(t.Context(), &r, r.Project, []string{"./x"})
	require.NoError(t, err)
}

func TestGuideRegistrationFailures(t *testing.T) {
	r := localRegistration(t, "helm")
	t.Chdir(r.Project)
	r.Interactive = true
	r.DryRun = false
	for _, args := range [][]string{{"missing"}, {r.Dir}} {
		r.Workspace = "other"
		require.Error(t, guideStackAdd(guideCommand(t), &r, r.Project, args))
	}
	r.Workspace = ""
	for _, i := range []int{0, 1, 2, 3} {
		t.Run(string(rune('a'+i)), func(t *testing.T) {
			local := r
			ans := append(make([]string, i), "ESC")
			guideAnswers(t, ans...)
			require.ErrorIs(t, guideStackAdd(guideCommand(t), &local, r.Project, []string{local.Dir}), errUtils.ErrUserAborted)
		})
	}
}

type legacyGuideAdapter struct {
	dryRuns, writes int
	interactive     bool
}

func (*legacyGuideAdapter) Kind() string      { return "example" }
func (*legacyGuideAdapter) Options() []string { return nil }
func (*legacyGuideAdapter) Detect(s adoption.Source) (adoption.Match, error) {
	return adoption.Match{Path: s.Path}, nil
}

func (a *legacyGuideAdapter) Adopt(_ context.Context, r *adoption.Registration, _ string) error {
	if r.DryRun {
		a.dryRuns++
	} else {
		a.writes++
		a.interactive = r.Interactive
	}
	return nil
}

func TestGuidePreservesLegacyAdapter(t *testing.T) {
	root := t.TempDir()
	a := &legacyGuideAdapter{}
	r := adoption.Registration{Adapters: adoption.Adapters{a}, Project: root, Dir: root, Stack: "dev", Output: io.Discard, Interactive: true}
	guideAnswers(t, "test", "y")
	require.NoError(t, guideStackAdd(guideCommand(t), &r, root, []string{root}))
	require.Equal(t, 1, a.dryRuns)
	require.Equal(t, 1, a.writes)
	require.True(t, a.interactive)
}

func TestGuideSavedInputChoices(t *testing.T) {
	r := localRegistration(t, "packer")
	r.Name = "image"
	r.VarFiles = []string{"first.pkrvars.hcl", "second.pkrvars.hcl"}
	for _, f := range r.VarFiles {
		writeAdoptionFile(t, filepath.Join(r.Dir, f), "x = 1")
	}
	require.NoError(t, r.Save(t.Context()))
	r.Config = localConfig(&r)
	r.VarFiles = nil
	t.Run("keep", func(t *testing.T) {
		guideAnswers(t, "1")
		chose, err := chooseAdoptionInputs(t.Context(), &r, r.Dir, "packer")
		require.NoError(t, err)
		require.True(t, chose)
		require.Equal(t, []string{"first.pkrvars.hcl", "second.pkrvars.hcl"}, r.VarFiles)
	})
	t.Run("cancel saved choice", func(t *testing.T) {
		r.VarFiles = nil
		guideAnswers(t, "ESC")
		_, err := chooseAdoptionInputs(t.Context(), &r, r.Dir, "packer")
		require.ErrorIs(t, err, errUtils.ErrUserAborted)
	})
	t.Run("explicit empty selection", func(t *testing.T) {
		r.VarFiles = nil
		r.ReplaceVarFiles = true
		guideAnswers(t, "1")
		chose, err := chooseAdoptionInputs(t.Context(), &r, r.Dir, "packer")
		require.NoError(t, err)
		require.True(t, chose)
		require.Empty(t, r.VarFiles)
	})
	t.Run("cancel fresh choice", func(t *testing.T) {
		guideAnswers(t, "ESC")
		_, err := chooseAdoptionInputs(t.Context(), &r, r.Dir, "packer")
		require.ErrorIs(t, err, errUtils.ErrUserAborted)
	})
	t.Run("invalid root", func(t *testing.T) {
		_, err := chooseAdoptionInputs(t.Context(), &r, filepath.Join(r.Dir, "missing"), "packer")
		require.Error(t, err)
	})
}

func TestAdoptionTextRejectsInvalidName(t *testing.T) {
	guideAnswers(t, "bad/name\nok")
	name, err := adoptionText(t.Context(), "Name", "dev", adoption.ValidName)
	require.NoError(t, err)
	require.Equal(t, "ok", name)
}

func TestDiscoverCoLocatedAtlantisAndTerraform(t *testing.T) {
	root := t.TempDir()
	writeAdoptionFile(t, filepath.Join(root, "main.tf"), "")
	file := filepath.Join(root, "atlantis.yaml")
	writeAdoptionFile(t, file, "version: 3\nprojects: []\n")
	found, err := stackAdapters().Discover(t.Context(), root)
	require.NoError(t, err)
	require.Equal(t, []adoption.Candidate{{Path: file, Kind: "atlantis"}}, found)
}

func TestGuideNamesAtlantisComponentsFromSelectedProjects(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "atlantis.yaml")
	writeAdoptionFile(t, file, "version: 3\nprojects: [{name: network, dir: infra}]\n")
	for _, project := range []string{"", "network"} {
		t.Run("project="+project, func(t *testing.T) {
			r := adoption.Registration{Adapters: stackAdapters(), Stack: "dev", AtlantisProject: project}
			a, dir, err := guidedSource(t.Context(), &r, root, []string{file})
			require.NoError(t, err)
			require.Equal(t, root, dir)
			if project == "" {
				guideAnswers(t) // The project picker will supply the component name.
			} else {
				guideAnswers(t, "") // Accept the selected project's name.
			}
			prompted, err := askDestination(guideCommand(t, "-s", "dev"), &r, a, dir)
			require.NoError(t, err)
			require.Equal(t, project != "", prompted)
			require.Equal(t, project, r.Name)
		})
	}
}

func TestGuideStopsBeforeWritingWhenInputsAreUnavailable(t *testing.T) {
	t.Run("missing discovery directory", func(t *testing.T) {
		r := localRegistration(t, "packer")
		r.Interactive = true
		guideAnswers(t)
		err := guideStackAdd(guideCommand(t), &r, filepath.Join(r.Project, "missing"), nil)
		require.ErrorIs(t, err, os.ErrNotExist)
		require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
	})
	t.Run("malformed saved stack", func(t *testing.T) {
		r := localRegistration(t, "packer")
		r.Interactive = true
		r.Name = "image"
		r.Config = localConfig(&r)
		path := filepath.Join(r.Config.StacksBaseAbsolutePath, "dev.yaml")
		const malformed = "components: [\n"
		writeAdoptionFile(t, path, malformed)
		guideAnswers(t)
		err := guideStackAdd(guideCommand(t, "-s", "dev", "--name", "image"), &r, r.Project, []string{r.Dir})
		require.Error(t, err)
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, malformed, string(content))
	})
	t.Run("invalid preview with an explicit Helm target", func(t *testing.T) {
		r := localRegistration(t, "helm")
		r.Interactive = true
		r.Stack, r.ReleaseName, r.Namespace = "bad/stack", "web", "team"
		guideAnswers(t)
		err := guideStackAdd(guideCommand(t, "-s", r.Stack, "--release-name", r.ReleaseName, "--namespace", r.Namespace), &r, r.Project, []string{r.Dir})
		require.ErrorIs(t, err, errUtils.ErrInvalidStackConfig)
		require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
	})
}

func TestReviewAtlantisInputChanges(t *testing.T) {
	for _, tc := range []struct {
		name, change, answer string
		confirmations        int
	}{
		{"reordered references", "order", "y", 2},
		{"decline new references", "order", "n", 2},
		{"cancel new references", "order", "esc", 2},
		{"edit live contents", "contents", "y", 1},
		{"workspace file appears", "workspace", "y", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "atlantis.yaml")
			module := filepath.Join(root, "infra")
			config := "version: 3\nprojects: [{name: app, dir: infra, workflow: deployed}]\nworkflows:\n  deployed:\n    plan:\n      steps: [init, {plan: {extra_args: [%s]}}]\n"
			writeAdoptionFile(t, source, fmt.Sprintf(config, "-var-file=a.tfvars, -var-file=b.tfvars"))
			writeAdoptionFile(t, filepath.Join(module, "main.tf"), "")
			for _, file := range []string{"a.tfvars", "b.tfvars"} {
				writeAdoptionFile(t, filepath.Join(module, file), "count = 1")
			}
			// This project has no version pin. PATH discovery requires an executable
			// entry, while registration must never invoke init, plan or apply.
			bin := t.TempDir()
			name := "terraform"
			if runtime.GOOS == "windows" {
				name += ".exe"
			}
			require.NoError(t, os.WriteFile(filepath.Join(bin, name), nil, 0o700))
			t.Setenv("PATH", bin)
			t.Setenv("TF_WORKSPACE", "")
			t.Setenv("TF_DATA_DIR", "")
			var out bytes.Buffer
			r := adoption.Registration{Project: root, Dir: source, Stack: "dev", Adapters: stackAdapters(), Interactive: true, AtlantisProject: "app", Output: &out}
			manifest := filepath.Join(root, "stacks", "dev.yaml")

			confirmations := 0
			old := runCreationForm
			t.Cleanup(func() { runCreationForm = old })
			runCreationForm = func(ctx context.Context, form *huh.Form) error {
				confirmations++
				require.LessOrEqual(t, confirmations, tc.confirmations)
				require.NoFileExists(t, manifest)
				require.NoFileExists(t, filepath.Join(root, "atmos.yaml"))
				answer := "y"
				if confirmations == 1 {
					require.Contains(t, out.String(), "a.tfvars")
					switch tc.change {
					case "order":
						writeAdoptionFile(t, source, fmt.Sprintf(config, "-var-file=b.tfvars, -var-file=a.tfvars"))
					case "contents":
						writeAdoptionFile(t, filepath.Join(module, "a.tfvars"), "count = 2")
					case "workspace":
						writeAdoptionFile(t, filepath.Join(module, "env", "default.tfvars"), "count = 3")
					}
				} else {
					require.Contains(t, out.String(), "Review the updated preview")
					_, refreshed, ok := strings.Cut(out.String(), "Review the updated preview")
					require.True(t, ok)
					if tc.change == "order" {
						require.Contains(t, refreshed, "b.tfvars")
						require.Contains(t, refreshed, "a.tfvars")
						require.Less(t, strings.Index(refreshed, "b.tfvars"), strings.Index(refreshed, "a.tfvars"))
					} else {
						require.Contains(t, refreshed, "env/default.tfvars")
					}
					answer = tc.answer
				}
				if answer == "esc" {
					return huh.ErrUserAborted
				}
				return form.WithAccessible(true).WithInput(strings.NewReader(answer + "\n")).WithOutput(io.Discard).RunWithContext(ctx)
			}
			err := reviewRegistration(t.Context(), &r, true)
			require.Equal(t, tc.confirmations, confirmations)
			if tc.answer != "y" {
				require.ErrorIs(t, err, errUtils.ErrUserAborted)
				require.NoFileExists(t, manifest)
				require.NoFileExists(t, filepath.Join(root, "atmos.yaml"))
				return
			}
			require.NoError(t, err)
			data, err := os.ReadFile(manifest)
			require.NoError(t, err)
			require.Contains(t, string(data), "!include")
			if tc.change == "order" {
				require.Contains(t, string(data), "b.tfvars")
				require.Contains(t, string(data), "a.tfvars")
				require.Less(t, strings.Index(string(data), "b.tfvars"), strings.Index(string(data), "a.tfvars"))
			}
		})
	}
}

func TestHelmPreviewRejectsChangedValuesTarget(t *testing.T) {
	r := localRegistration(t, "helm")
	base := filepath.Join(r.Dir, "base.yaml")
	prod := filepath.Join(r.Dir, "prod.yaml")
	link := filepath.Join(r.Dir, "selected.yaml")
	writeAdoptionFile(t, base, "tag: base\n")
	writeAdoptionFile(t, prod, "tag: prod\n")
	require.NoError(t, os.Symlink(base, link))
	r.Values = []string{link}
	var log bytes.Buffer
	r.Output = &log
	preview, err := previewRegistration(t.Context(), &r)
	require.NoError(t, err)
	require.Contains(t, log.String(), "base.yaml")
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Symlink(prod, link))
	require.ErrorIs(t, preview.Save(t.Context()), adoption.ErrPreviewChanged)
	manifest := filepath.Join(r.Project, "stacks", "dev.yaml")
	require.NoFileExists(t, manifest)
	require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
	log.Reset()
	updated, err := previewRegistration(t.Context(), preview)
	require.NoError(t, err)
	require.Contains(t, log.String(), "prod.yaml")
	require.NoError(t, updated.Save(t.Context()))
	saved, err := os.ReadFile(manifest)
	require.NoError(t, err)
	require.Contains(t, string(saved), "prod.yaml")
}

func TestChangedBackendRequiresFreshSharingApproval(t *testing.T) {
	project := t.TempDir()
	dir := filepath.Join(project, "infra", "net")
	backendFile := filepath.Join(dir, "main.tf")
	writeBackend := func(target string) {
		writeAdoptionFile(t, backendFile, fmt.Sprintf("terraform {\n backend \"local\" {\n  path = %q\n }\n}", target))
	}
	writeBackend("first.tfstate")
	writeAdoptionFile(t, filepath.Join(project, "stacks", "dev.yaml"), "components: {terraform: {existing: {metadata: {component: infra/net, terraform_workspace: default}}}}")
	bin := t.TempDir()
	name := "terraform"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	require.NoError(t, os.WriteFile(filepath.Join(bin, name), nil, 0o700))
	t.Setenv("PATH", bin)
	t.Setenv("TF_WORKSPACE", "")
	t.Setenv("TF_DATA_DIR", "")
	var output bytes.Buffer
	r := adoption.Registration{Project: project, Dir: dir, Stack: "prod", Explicit: "terraform", Workspace: "default", Adapters: stackAdapters(), Output: &output, ShareState: true}
	old := runCreationForm
	t.Cleanup(func() { runCreationForm = old })
	runCreationForm = func(ctx context.Context, form *huh.Form) error {
		writeBackend("replacement.tfstate")
		return form.WithAccessible(true).WithInput(strings.NewReader("y\n")).WithOutput(io.Discard).RunWithContext(ctx)
	}
	err := reviewRegistration(t.Context(), &r, true)
	require.ErrorContains(t, err, "component existing in Atmos stack dev", "changed shared target requires a fresh decision")
	require.ErrorContains(t, err, "replacement.tfstate")
	require.NoFileExists(t, filepath.Join(project, "stacks", "prod.yaml"))
}
