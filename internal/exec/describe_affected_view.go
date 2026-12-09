package exec

import (
	"fmt"

	"github.com/go-git/go-git/v5/plumbing"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/internal/tui/templates/term"
	atmosgit "github.com/cloudposse/atmos/pkg/git"
	ghactions "github.com/cloudposse/atmos/pkg/github/actions"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/matrix"
	"github.com/cloudposse/atmos/pkg/pager"
	"github.com/cloudposse/atmos/pkg/pro"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
	u "github.com/cloudposse/atmos/pkg/utils"
	atmosYaml "github.com/cloudposse/atmos/pkg/yaml"
)

func (d *describeAffectedExec) view(a *DescribeAffectedCmdArgs, repoUrl string, headHead, baseHead *plumbing.Reference, affected []schema.Affected) error {
	// Handle matrix format specially - it bypasses the normal view flow.
	if a.Format == "matrix" {
		entries := convertAffectedToMatrix(affected)

		// Resolve output file: explicit flag > CI auto-detect > stdout.
		outputFile := a.GithubOutputFile
		if outputFile == "" && d.atmosConfig.CI.Enabled {
			outputFile = ghactions.GetOutputPath()
		}
		return matrix.WriteOutput(entries, outputFile)
	}

	// Reject --output-file for non-matrix formats — it would be silently ignored.
	if a.GithubOutputFile != "" {
		return fmt.Errorf("%w: --output-file is only supported with --format=matrix", errUtils.ErrInvalidFlag)
	}

	if a.Query == "" {
		if err := d.uploadableQuery(a, repoUrl, headHead, baseHead, affected); err != nil {
			return err
		}
	} else {
		res, err := atmosYaml.EvaluateYqExpressionWithSources(d.atmosConfig, affected, a.Query)
		if err != nil {
			return err
		}

		err = viewWithScroll(&viewWithScrollProps{d.pageCreator, term.IsTTYSupportForStdout, d.printOrWriteToFile, d.atmosConfig, "Affected components and stacks", a.Format, a.OutputFile, res})
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *describeAffectedExec) uploadableQuery(args *DescribeAffectedCmdArgs, repoUrl string, headHead, baseHead *plumbing.Reference, affected []schema.Affected) error {
	log.Debug("Affected components and stacks:")

	// When uploading, suppress the large JSON dump unless verbose mode or file output is requested.
	if !args.Upload || args.Verbose || args.OutputFile != "" {
		err := viewWithScroll(&viewWithScrollProps{d.pageCreator, d.IsTTYSupportForStdout, d.printOrWriteToFile, d.atmosConfig, "Affected components and stacks", args.Format, args.OutputFile, affected})
		if err != nil {
			return err
		}
	}

	if !args.Upload {
		return nil
	}

	// Validate that the CI event is one Atmos Pro can correlate when uploading.
	// Supported events: pull_request, pull_request_target, and merge_group (GitHub merge queue).
	// Push events and other ad-hoc triggers cannot be correlated to a check run.
	if args.CIEventType != "" &&
		args.CIEventType != "pull_request" &&
		args.CIEventType != "pull_request_target" &&
		args.CIEventType != "merge_group" {
		return errUtils.Build(
			fmt.Errorf("%w: detected CI event %q, but Atmos Pro only supports pull_request, pull_request_target, and merge_group events", errUtils.ErrUploadRequiresSupportedEvent, args.CIEventType),
		).
			WithHint("Trigger your workflow on pull_request, pull_request_target, or merge_group events when using --upload.").
			WithHint("Push events and other ad-hoc triggers cannot be correlated to an Atmos Pro check run.").
			WithHint("See https://atmos.tools/cli/configuration/settings/pro for supported CI configurations.").
			Err()
	}

	repoURLParts, err := atmosgit.ParseRepoURL(repoUrl)
	if err != nil {
		return err
	}

	log.Debug("Creating API client")
	apiClient, err := pro.NewAtmosProAPIClientFromEnv(d.atmosConfig)
	if err != nil {
		return errUtils.Build(
			fmt.Errorf("%w: %w", errUtils.ErrFailedToCreateAPIClient, err),
		).
			WithHint("Ensure your GitHub Actions workflow has `id-token: write` permission for OIDC authentication.").
			WithHint("Verify that `ATMOS_PRO_WORKSPACE_ID` is set to the correct workspace ID for this repository.").
			WithHint("See https://atmos.tools/pro for authentication setup.").
			Err()
	}

	// Use the PR head SHA from the CI event payload when available.
	// This ensures the upload SHA matches what Atmos Pro indexed from the webhook,
	// regardless of which commit the workflow has checked out (e.g., merge commit vs PR head).
	headSHA := headHead.Hash().String()
	if args.HeadSHAOverride != "" {
		headSHA = args.HeadSHAOverride
		log.Debug("Using PR head SHA for upload correlation", "headSHA", headSHA, "localHEAD", headHead.Hash().String())
	}

	req := dtos.UploadAffectedStacksRequest{
		HeadSHA:   headSHA,
		BaseSHA:   baseHead.Hash().String(),
		RepoURL:   repoUrl,
		RepoName:  repoURLParts.Name,
		RepoOwner: repoURLParts.Owner,
		RepoHost:  repoURLParts.Host,
		Stacks:    affected,
	}

	log.Debug("Preparing upload affected stacks request", "req", req)

	if uploadErr := apiClient.UploadAffectedStacks(&req); uploadErr != nil {
		ui.Error("Failed to upload affected stacks to Atmos Pro")
		return uploadErr
	}

	ui.Successf("Uploaded %d affected component(s) to Atmos Pro", len(affected))

	return nil
}

type viewWithScrollProps struct {
	pageCreator           pager.PageCreator
	isTTYSupportForStdout func() bool
	printOrWriteToFile    func(atmosConfig *schema.AtmosConfiguration, format string, file string, data any) error
	atmosConfig           *schema.AtmosConfiguration
	displayName           string
	format                string
	file                  string
	res                   any
}

func viewWithScroll(v *viewWithScrollProps) error {
	if v.atmosConfig.Settings.Terminal.IsPagerEnabled() && v.file == "" {
		err := viewConfig(&viewConfigProps{v.pageCreator, v.isTTYSupportForStdout, v.atmosConfig, v.displayName, v.format, v.res})
		switch err.(type) {
		case DescribeConfigFormatError:
			return err
		case nil:
			return nil
		default:
			log.Debug("Failed to use pager")
		}
	}

	err := v.printOrWriteToFile(v.atmosConfig, v.format, v.file, v.res)
	if err != nil {
		return err
	}
	return nil
}

type viewConfigProps struct {
	pageCreator           pager.PageCreator
	isTTYSupportForStdout func() bool
	atmosConfig           *schema.AtmosConfiguration
	displayName           string
	format                string
	data                  any
}

func viewConfig(v *viewConfigProps) error {
	if !v.isTTYSupportForStdout() {
		return ErrTTYNotSupported
	}
	var content string
	var err error
	switch v.format {
	case "yaml":
		content, err = u.GetHighlightedYAML(v.atmosConfig, v.data)
		if err != nil {
			return err
		}
	case "json":
		content, err = u.GetHighlightedJSON(v.atmosConfig, v.data)
		if err != nil {
			return err
		}
	default:
		return DescribeConfigFormatError{
			v.format,
		}
	}
	if err := v.pageCreator.Run(v.displayName, content); err != nil {
		return err
	}
	return nil
}

// convertAffectedToMatrix converts the affected list to matrix entries.
func convertAffectedToMatrix(affected []schema.Affected) []matrix.Entry {
	entries := make([]matrix.Entry, 0, len(affected))
	for i := range affected {
		a := &affected[i]
		entries = append(entries, matrix.Entry{
			Stack:         a.Stack,
			Component:     a.Component,
			ComponentPath: a.ComponentPath,
			ComponentType: a.ComponentType,
		})
	}
	return entries
}
