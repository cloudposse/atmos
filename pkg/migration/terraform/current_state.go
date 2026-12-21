package terraform

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
)

const corroboratedCurrentState = "terraform-current-state"

// CorroborateCurrentState compares the version-specific API snapshot with a
// read-only pull from an already initialized original Terraform root.
func CorroborateCurrentState(fetch Fetch, token string, originals func() []Original) Fetch {
	defer perf.Track(nil, "terraform.CorroborateCurrentState")()
	return corroborateCurrentState(fetch, func(ctx context.Context, q *adoption.Request) ([]byte, error) {
		for _, o := range originals() {
			if o.Unit == q.Selection.ID && o.Component == "" {
				return pullCurrentState(ctx, o.Path, token)
			}
		}
		return nil, ErrIdentity
	})
}

func corroborateCurrentState(fetch Fetch, pull func(context.Context, *adoption.Request) ([]byte, error)) Fetch {
	return func(ctx context.Context, q *adoption.Request) (*adoption.Evidence, error) {
		ev, err := fetch(ctx, q)
		if err != nil || !canCorroborate(q, ev) {
			return ev, err
		}
		return corroborate(ctx, fetch, pull, q, ev)
	}
}

// NeedsCorroboration identifies weak source metadata, never authorization.
func NeedsCorroboration(identity string) bool {
	defer perf.Track(nil, "terraform.NeedsCorroboration")()
	return identity == "unverifiable" || identity == "legacy-md5-only"
}

func canCorroborate(q *adoption.Request, ev *adoption.Evidence) bool {
	return ev != nil && ev.State != nil && ev.Problem == "" && NeedsCorroboration(ev.Identity) &&
		q.Action == "" && q.Archive == "" && q.Selection.Kind == workspaceUnit
}

func corroborate(ctx context.Context, fetch Fetch, pull func(context.Context, *adoption.Request) ([]byte, error), q *adoption.Request, ev *adoption.Evidence) (*adoption.Evidence, error) {
	withSnapshot := *q
	withSnapshot.IncludeSnapshot = true
	snapshot, err := fetch(ctx, &withSnapshot)
	if err != nil {
		return nil, err
	}
	if !sameCurrentEvidence(ev, snapshot) || digest(snapshot.Snapshot) != ev.Digest {
		return nil, ErrChanged
	}
	if !matchesEngineState(ctx, pull, q, snapshot) {
		return ev, nil
	}
	after, err := fetch(ctx, q)
	if err != nil {
		return nil, err
	}
	if !sameCurrentEvidence(ev, after) {
		return nil, ErrChanged
	}
	result := *after
	result.Identity = corroboratedCurrentState
	if q.IncludeSnapshot {
		result.Snapshot = snapshot.Snapshot
	}
	return &result, nil
}

func matchesEngineState(ctx context.Context, pull func(context.Context, *adoption.Request) ([]byte, error), q *adoption.Request, snapshot *adoption.Evidence) bool {
	current, err := pull(ctx, q)
	return err == nil && sameStateJSON(snapshot.Snapshot, current, snapshot.State.Serial)
}

func sameCurrentEvidence(before, after *adoption.Evidence) bool {
	return after != nil && after.Problem == "" && before.Revision == after.Revision &&
		before.Digest == after.Digest && before.Identity == after.Identity && reflect.DeepEqual(before.State, after.State)
}

func sameStateJSON(snapshot, current []byte, serial int64) bool {
	decode := func(raw []byte) map[string]any {
		var state map[string]any
		if len(raw) > protocol.MaxSize || !json.Valid(raw) {
			return nil
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if d.Decode(&state) != nil {
			return nil
		}
		return state
	}
	source := decode(snapshot)
	lineage, _ := source["lineage"].(string)
	n, _ := source["serial"].(json.Number)
	got, err := n.Int64()
	pulled := decode(current)
	// State pull may rewrite only the top-level writer version. Normalize the
	// decoded copies, leaving the original snapshot and its digest untouched.
	if validWriterVersion(source) && validWriterVersion(pulled) {
		delete(source, "terraform_version")
		delete(pulled, "terraform_version")
	}
	return lineage != "" && err == nil && got == serial && reflect.DeepEqual(source, pulled)
}

func validWriterVersion(state map[string]any) bool {
	value, _ := state["terraform_version"].(string)
	_, err := semver.StrictNewVersion(value)
	return err == nil
}

func pullCurrentState(ctx context.Context, root, token string) ([]byte, error) {
	bin, err := exec.LookPath("terraform")
	if err != nil || !filepath.IsAbs(bin) || !filepath.IsAbs(root) || !hasHCPCloudBlock(root) {
		return nil, ErrIdentity
	}
	home, err := os.MkdirTemp("", "atmos-source-login-")
	if err != nil {
		return nil, ErrIdentity
	}
	defer func() { _ = os.RemoveAll(home) }()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "state", "pull") // #nosec G204 -- installed Terraform with fixed read-only arguments.
	cmd.Dir = root
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "APPDATA=" + home, "CHECKPOINT_DISABLE=1", "TF_IN_AUTOMATION=1", "TF_TOKEN_app_terraform_io=" + token}
	var out snapshotOutput
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, ErrIdentity
	}
	return out.data.Bytes(), nil
}

type snapshotOutput struct{ data bytes.Buffer }

func (b *snapshotOutput) Write(p []byte) (int, error) {
	defer perf.Track(nil, "terraform.snapshotOutput.Write")()
	if len(p) > protocol.MaxSize-b.data.Len() {
		return 0, ErrTooLarge
	}
	return b.data.Write(p)
}

func hasHCPCloudBlock(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".tf") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			continue
		}
		file, diags := hclsyntax.ParseConfig(body, entry.Name(), hcl.InitialPos)
		if !diags.HasErrors() && hasCloudBlock(file.Body.(*hclsyntax.Body)) {
			return true
		}
	}
	return false
}

func hasCloudBlock(body *hclsyntax.Body) bool {
	for _, block := range body.Blocks {
		if block.Type != "terraform" {
			continue
		}
		for _, child := range block.Body.Blocks {
			if isHCPConnection(child) {
				return true
			}
		}
	}
	return false
}

func isHCPConnection(block *hclsyntax.Block) bool {
	remote := block.Type == "backend" && len(block.Labels) == 1 && block.Labels[0] == "remote"
	if block.Type != "cloud" && !remote {
		return false
	}
	hostname, explicit := block.Body.Attributes["hostname"]
	if !explicit {
		return true
	}
	value, diags := hostname.Expr.Value(nil)
	return !diags.HasErrors() && value.IsKnown() && !value.IsNull() && value.Type() == cty.String && value.AsString() == "app.terraform.io"
}
