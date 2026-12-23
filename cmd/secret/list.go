package secret

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/list/column"
	"github.com/cloudposse/atmos/pkg/list/filter"
	"github.com/cloudposse/atmos/pkg/list/format"
	"github.com/cloudposse/atmos/pkg/list/renderer"
	listSort "github.com/cloudposse/atmos/pkg/list/sort"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/secrets"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/spinner"
)

// flagFormat is the name of the output-format flag.
const flagFormat = "format"

// flagVerify is the name of the flag that opts into contacting remote backends to confirm
// initialization status. Listing is credential-free by default (remote backends show "unknown");
// --verify authenticates a read/describe identity and checks them for real.
const flagVerify = "verify"

var listParser *flags.StandardParser

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List declared secrets and their initialization status.",
	Long:  "List the secrets declared for a component in a stack, showing each secret's backend provider and whether it is initialized.",
	Args:  cobra.NoArgs,
	RunE:  runSecretList,
}

func init() {
	listParser = flags.NewStandardParser(
		flags.WithBoolFlag("verbose", "v", false, "Show declaration descriptions"),
		flags.WithBoolFlag(flagVerify, "", false, "Contact remote backends to confirm each secret's initialization status (requires credentials). Local backends (e.g. SOPS) are always checked; without --verify, remote-store secrets show an unknown status."),
		flags.WithStringFlag(flagFormat, "f", "", "Output format: table, json, yaml, csv, tsv"),
		flags.WithEnvVars(flagFormat, "ATMOS_SECRET_LIST_FORMAT"),
		flags.WithValidValues(flagFormat, "table", "json", "yaml", "csv", "tsv"),
	)
	listParser.RegisterFlags(listCmd)

	if err := listParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}
	internal.RegisterCommandMetadata(
		listCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/secret/list"),
	)
}

func runSecretList(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "secret.runSecretList")()

	facet, err := parseFacets(cmd)
	if err != nil {
		return err
	}

	v := viper.GetViper()
	if err := listParser.BindFlagsToViper(cmd, v); err != nil {
		return err
	}

	verbose := v.GetBool("verbose")
	verify := v.GetBool(flagVerify)
	outputFormat := format.Format(v.GetString(flagFormat))

	// Fully scoped (both facets) → fast single-scope path, honoring --identity.
	if facet.Stack != "" && facet.Component != "" {
		var progress *spinner.Spinner
		if verify {
			progress = spinner.New(fmt.Sprintf("Verifying secrets for %s/%s", facet.Stack, facet.Component))
			progress.Start()
		}
		svc, err := loadServiceForListFn(facet, verify)
		if err != nil {
			if progress != nil {
				progress.Error("Secret verification failed")
			}
			return err
		}
		rows := statusesToData(facet.Stack, facet.Component, svc.Status(verify))
		if progress != nil {
			progress.Success(fmt.Sprintf("Verified secrets for %s/%s", facet.Stack, facet.Component))
		}
		empty := fmt.Sprintf("No secrets declared for component %q in stack %q.", facet.Component, facet.Stack)
		return renderSecretRows(rows, verbose, outputFormat, empty)
	}

	// Enumerate across every matching (stack, component) instance. --verify is explicit consent
	// to authenticate and check every remote backend; users can scope stack/component to reduce
	// that work when they do not need a repository-wide result.
	rows, err := enumeratedSecretRows(facet, verify)
	if err != nil {
		return err
	}
	return renderSecretRows(rows, verbose, outputFormat, emptyListMessage(facet))
}

// enumeratedSecretRows builds list rows across all (stack, component) instances matching the
// facets. Shared secrets are de-duplicated to a single row per storage location — stack-scoped
// to one row per (stack, secret) shown with a `*` component, global to one row per secret shown
// with a `*` stack and component — they are inherited into every consumer but stored once.
//
//nolint:gocognit,revive // Coordinates spinner lifecycle, per-scope auth, and row rendering in one pass.
func enumeratedSecretRows(facet secretScope, verify bool) ([]map[string]any, error) {
	var progress *spinner.Spinner
	if verify {
		progress = spinner.New("Discovering declared secrets to verify")
		progress.Start()
	}
	entries, atmosConfig, err := enumerateScopesFn(facet)
	if err != nil {
		if !isPartialEnumeration(err) {
			if progress != nil {
				progress.Error("Secret verification failed")
			}
			return nil, err
		}
		// A component that cannot be evaluated is named and skipped; its healthy siblings are still
		// listed so one broken component never hides every other secret.
		ui.Warningf("Some components were skipped because their secret declarations could not be evaluated: %v", err)
	}

	var rows []map[string]any
	seenShared := make(map[string]bool)
	for index, entry := range entries {
		var statuses []secrets.Status
		// A shared secret already listed is stored once, so it is not checked again.
		skipListed := secrets.WithStatusSkip(func(d *secrets.Declaration) bool {
			key := sharedSecretKey(entry.Stack, d)
			return key != "" && seenShared[key]
		})
		if verify {
			progress.Update(fmt.Sprintf("Verifying %s/%s (%d/%d)", entry.Stack, entry.Component, index+1, len(entries)))
			// Each component can select a distinct identity or store configuration, so load it
			// through the normal authenticated path before checking its remote backends.
			svc, loadErr := loadServiceForListFn(secretScope{
				Stack:         entry.Stack,
				Component:     entry.Component,
				ComponentType: facet.ComponentType,
				Identity:      facet.Identity,
				CommandPath:   facet.CommandPath,
			}, true)
			if loadErr != nil {
				progress.Error(fmt.Sprintf("Secret verification failed for %s/%s", entry.Stack, entry.Component))
				return nil, loadErr
			}
			statuses = svc.Status(true, skipListed)
		} else {
			svc := secrets.NewService(atmosConfig, entry.Stack, entry.Component, entry.Section)
			// Credential-free enumeration reports remote stores as unknown; local backends
			// (e.g. SOPS) can still answer their status without authentication.
			statuses = svc.Status(false, skipListed)
		}
		for i := range statuses {
			st := &statuses[i]
			// Status already left out shared secrets listed earlier.
			if key := sharedSecretKey(entry.Stack, &st.Declaration); key != "" {
				seenShared[key] = true
			}
			switch st.Declaration.Scope {
			case secrets.ScopeGlobal:
				rows = append(rows, statusRow("*", "*", st))
			case secrets.ScopeStack:
				rows = append(rows, statusRow(entry.Stack, "*", st))
			default:
				rows = append(rows, statusRow(entry.Stack, entry.Component, st))
			}
		}
	}
	if progress != nil {
		progress.Success(fmt.Sprintf("Verified secret status for %d component instance(s)", len(entries)))
	}
	return rows, nil
}

// sharedSecretKey returns the key that identifies a shared secret's single storage location:
// one per secret for global scope, one per (stack, secret) for stack scope. It is empty for an
// instance-scoped secret, which is listed for each instance.
func sharedSecretKey(stack string, decl *secrets.Declaration) string {
	switch decl.Scope {
	case secrets.ScopeGlobal:
		return "global\x00" + decl.Name
	case secrets.ScopeStack:
		return stack + "\x00" + decl.Name
	default:
		return ""
	}
}

// emptyListMessage returns the "nothing found" message scoped to the active facets.
func emptyListMessage(facet secretScope) string {
	switch {
	case facet.Stack != "":
		return fmt.Sprintf("No secrets declared in stack %q.", facet.Stack)
	case facet.Component != "":
		return fmt.Sprintf("No secrets declared for component %q in any stack.", facet.Component)
	default:
		return "No secrets declared in any stack."
	}
}

// renderSecretRows renders secret rows via the pkg/list rendering pipeline.
// It is TTY-aware: styled table on TTY, plain/delimited when piped.
func renderSecretRows(rows []map[string]any, verbose bool, outputFormat format.Format, emptyMessage string) error {
	defer perf.Track(nil, "secret.renderSecretRows")()

	if len(rows) == 0 {
		ui.Info(emptyMessage)
		return nil
	}

	columns := secretListColumns(verbose)
	if rowsHaveReason(rows) {
		columns = append(columns, column.Config{Name: "Reason", Value: "{{ .reason }}"})
	}

	selector, err := column.NewSelector(columns, column.BuildColumnFuncMap())
	if err != nil {
		return fmt.Errorf("error creating column selector: %w", err)
	}

	// Default sort: stack ascending, secret ascending.
	sorters := []*listSort.Sorter{
		listSort.NewSorter("Stack", listSort.Ascending),
		listSort.NewSorter("Secret", listSort.Ascending),
	}

	var filters []filter.Filter

	r := renderer.New(filters, selector, sorters, outputFormat, "")
	return r.Render(rows)
}

// statusesToData converts []secrets.Status for a single (stack, component) to renderer rows.
func statusesToData(stack, component string, statuses []secrets.Status) []map[string]any {
	rows := make([]map[string]any, 0, len(statuses))
	for i := range statuses {
		rows = append(rows, statusRow(stack, component, &statuses[i]))
	}
	return rows
}

// statusRow converts a single status into a renderer row.
func statusRow(stack, component string, st *secrets.Status) map[string]any {
	return map[string]any{
		"stack":       stack,
		"component":   component,
		"secret":      st.Declaration.Name,
		"scope":       scopeLabel(st.Declaration.Scope),
		"provider":    backendLabel(&st.Declaration),
		"status":      statusLabel(st),
		"description": st.Declaration.Description,
		"reason":      st.Reason,
	}
}

// rowsHaveReason reports whether any row carries a reason, so the Reason column only appears when
// there is something to explain (an unresolved selector or an error).
func rowsHaveReason(rows []map[string]any) bool {
	for _, row := range rows {
		if reason, _ := row["reason"].(string); reason != "" {
			return true
		}
	}
	return false
}

// scopeLabel returns the display scope for a declaration, defaulting empty to "instance".
func scopeLabel(scope secrets.Scope) string {
	switch scope {
	case secrets.ScopeStack, secrets.ScopeGlobal:
		return string(scope)
	default:
		return string(secrets.ScopeInstance)
	}
}

// secretListColumns returns column configuration for secret list output.
// When verbose is true, a Description column is appended.
func secretListColumns(verbose bool) []column.Config {
	cols := []column.Config{
		{Name: "Stack", Value: "{{ .stack }}"},
		{Name: "Component", Value: "{{ .component }}"},
		{Name: "Secret", Value: "{{ .secret }}"},
		{Name: "Scope", Value: "{{ .scope }}"},
		{Name: "Provider", Value: "{{ .provider }}"},
		{Name: "Status", Value: "{{ .status }}"},
	}
	if verbose {
		cols = append(cols, column.Config{Name: "Description", Value: "{{ .description }}"})
	}
	return cols
}

// backendLabel returns a short backend identifier for display.
func backendLabel(decl *secrets.Declaration) string {
	if decl.BackendName == "" {
		return "(none)"
	}
	return string(decl.BackendType) + ":" + yamlsource.Expression(decl.BackendName)
}

// statusLabel returns the initialization status text for a secret.
func statusLabel(st *secrets.Status) string {
	if st.Err != nil {
		return "error"
	}
	if st.Unresolved {
		// The backend is a selector (e.g. !aws.cloudformation.output) that is only evaluated with
		// credentials; the Reason column says how to resolve it.
		return "unresolved"
	}
	if st.Unknown {
		// Not checked: the backend is remote and verification was not requested. Use --verify
		// to contact the backend for an authoritative initialized/missing answer.
		return "unknown"
	}
	if st.Initialized {
		return "initialized"
	}
	return "missing"
}
