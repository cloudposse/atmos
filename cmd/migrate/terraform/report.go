package terraform

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/internal/tui/templates/term"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

// Reconstruct an allowlisted review command, never the process arguments,
// token, old approval or permission to acquire a lock.
func (o *migrationFlags) reviewCommand(retry []string) string {
	args := []string{"atmos", "migrate", "plan", "--interactive=false"}
	add := func(flag, value string) {
		if value != "" {
			args = append(args, "--"+flag+"='"+strings.ReplaceAll(value, "'", "'\\''")+"'")
		}
	}
	flag := func(name string, enabled bool) {
		if enabled {
			args = append(args, "--"+name)
		}
	}
	d := &o.dest
	add("project", o.project)
	add("host", o.host)
	add("inputs", o.inputs)
	add("engine", d.Engine)
	add("backend", d.Backend)
	add("bucket", d.Bucket)
	add("region", d.Region)
	add("aws-account", d.ExpectedAccount)
	add("aws-profile", d.Profile)
	add("kms-key-id", d.KMS)
	add("key-template", d.KeyTemplate)
	add("workspace-key-prefix", d.WorkspacePrefix)
	add("terraform-workspace", d.Workspace)
	add("history-prefix", d.HistoryPrefix)
	add("storage-account", d.Account)
	add("resource-group", d.ResourceGroup)
	add("container", d.Container)
	add("subscription", d.Subscription)
	add("parallel", strconv.Itoa(o.filter.Parallel))
	flag("history", d.History)
	flag("final-copy", d.Final)
	flag("token-stdin", o.stdin)
	flag("metadata-only", o.metadataOnly)
	flag("state-only", o.stateOnly)
	flag("all-workspaces", o.filter.Workspaces.All)
	flag("all-stacks", o.filter.Stacks.All)
	flag("all-deployments", o.filter.Deployments.All)
	for _, item := range []struct {
		key    string
		values []string
	}{
		{"workspace", o.filter.Workspaces.IDs},
		{"stack-id", o.filter.Stacks.IDs},
		{"deployment", o.filter.Deployments.IDs},
		{"include", o.filter.Include},
		{"exclude", o.filter.Exclude},
		{"tag", o.filter.Tags},
		{"retry-unit", retry},
	} {
		for _, v := range item.values {
			add(item.key, reviewSliceValue(v))
		}
	}
	return strings.Join(args, " ")
}

// pflag parses each repeated StringSlice argument as one CSV record.
func reviewSliceValue(value string) string {
	if value == "" {
		return `""`
	}
	var field strings.Builder
	writer := csv.NewWriter(&field)
	// strings.Builder writes always succeed.
	_ = writer.Write([]string{value})
	writer.Flush()
	return strings.TrimSuffix(field.String(), "\n")
}

type result struct {
	Unit   string `json:"unit"`
	Key    string `json:"key,omitempty"`
	Status string `json:"status"`
}

func (o *migrationFlags) report(cmd *cobra.Command, p *migration.Plan, r *migration.Run, err error) error {
	summary := map[string]any{"digest": p.Digest, "exit_verified": false, "no_state": p.NoState, "review_command": o.reviewCommand(o.filter.Retry), "warnings": migrationWarnings}
	failed := slices.Clone(p.Failed)
	if err != nil && r != nil && r.Current != "" {
		failed = append(failed, r.Current)
	}
	summary["outcomes"] = migrationOutcomes(p, r, err != nil)

	if err != nil {
		o.failure(summary, failed, p)
	} else {
		summary["zero_change_plans"] = p.ConfiguredCount()
		if cmd.Name() == "rehearse" {
			summary["rehearsed"] = len(p.Targets)
		} else {
			summary["state_readbacks"] = len(p.Targets)
			summary["source_locks_retained"] = p.Destination.Final
		}
	}
	if encodeErr := json.NewEncoder(cmd.OutOrStdout()).Encode(summary); encodeErr != nil {
		return encodeErr
	}
	return err
}

var migrationWarnings = []string{"Review variables, policies, VCS, run triggers and external state readers separately.", "No writer handoff or cutover is performed."}

func (o *migrationFlags) printPlan(cmd *cobra.Command, p *migration.Plan) error {
	return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
		*migration.Plan
		Command  string   `json:"review_command"`
		Warnings []string `json:"warnings"`
	}{p, o.reviewCommand(o.filter.Retry), migrationWarnings})
}

func progressReporter(cmd *cobra.Command, r *migration.Run) {
	r.Status = map[string]string{}
	accessible, _ := cmd.Flags().GetBool("accessible")
	r.Progress = func(id, key, stage string) {
		r.Status[key] = stage
		if !accessible {
			style := theme.GetInfoStyle()
			if stage == "verified" || stage == "rehearsed" {
				style = theme.GetSuccessStyle()
			}
			stage = style.Render(stage)
		}
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s %s %s\n", id, key, stage)
	}
}

func runGuidedProgress(cmd *cobra.Command, run *migration.Run, label string, operation func(context.Context, *migration.Run) error, writePlan *migration.Plan) error {
	accessible, _ := cmd.Flags().GetBool("accessible")
	if accessible || !term.IsTTYSupportForStdout() {
		progressReporter(cmd, run)
		return operation(cmd.Context(), run)
	}
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	initial := label
	if writePlan != nil && len(writePlan.Targets) == 1 {
		initial = writeProgressLabel(&writePlan.Destination, writePlan.Targets[0].Key)
	}
	progress := spinner.New(initial)
	progress.SetInterruptHandler(cancel)
	progress.Start()
	defer progress.Stop()
	run.Status = map[string]string{}
	run.Progress = func(id, key, stage string) {
		run.Status[key] = stage
		if writePlan != nil {
			progress.Update(guidedProgressMessage(writeProgressLabel(&writePlan.Destination, key), stage))
			return
		}
		progress.Update(guidedProgressMessage(fmt.Sprintf("%s · `%s`", label, id), stage))
	}
	if err := operation(ctx, run); err != nil {
		return err
	}
	return ctx.Err()
}

func guidedProgressMessage(label, stage string) string {
	return ui.FormatInline(label) + " " + theme.GetCurrentStyles().Muted.Render("("+stage+")")
}

func writeProgressLabel(d *migration.Destination, key string) string {
	return "Writing state to `" + stateLocation(d, key) + "`"
}

func stateLocation(d *migration.Destination, key string) string {
	switch d.Backend {
	case "s3":
		return fmt.Sprintf("s3://%s/%s", d.Bucket, key)
	case azureDestination:
		return fmt.Sprintf("%s/%s/%s", d.Account, d.Container, key)
	default:
		return key
	}
}

func migrationOutcomes(p *migration.Plan, r *migration.Run, failed bool) []result {
	var outcomes []result
	for i := range p.Targets {
		t := &p.Targets[i]
		status := "pending"
		if r != nil {
			status = r.Status[t.Key]
		}
		if status == "" {
			status = "pending"
		}
		if failed && r != nil && r.CurrentKey == t.Key && r.Current == t.Selection.ID {
			status = "failed"
		}
		outcomes = append(outcomes, result{Unit: t.Selection.ID, Key: t.Key, Status: status})
	}
	for _, id := range p.Failed {
		outcomes = append(outcomes, result{Unit: id, Status: "failed"})
	}

	return outcomes
}

func (o *migrationFlags) failure(summary map[string]any, failed []string, p *migration.Plan) {
	summary["failed"] = failed
	if len(failed) > 0 {
		summary["retry_command"] = o.reviewCommand(failed)
	}
	if p.Destination.Final {
		summary["recovery"] = "Inspect the protected lock records and each workspace owner and reason before manual recovery. Atmos never unlocks."
	}
}
