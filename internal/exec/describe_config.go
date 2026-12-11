package exec

import (
	"fmt"

	"github.com/cloudposse/atmos/internal/tui/templates/term"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/pager"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
	atmosYaml "github.com/cloudposse/atmos/pkg/yaml"
)

const describeConfigTitle = "Atmos Config"

type DescribeConfigFormatError struct {
	format string
}

func (e DescribeConfigFormatError) Error() string {
	return fmt.Sprintf("invalid 'format': %s", e.format)
}

var ErrTTYNotSupported = fmt.Errorf("tty not supported for this command")

type describeConfigExec struct {
	atmosConfig           *schema.AtmosConfiguration
	pageCreator           pager.PageCreator
	printOrWriteToFile    func(atmosConfig *schema.AtmosConfiguration, format string, file string, data any) error
	IsTTYSupportForStdout func() bool
}

func NewDescribeConfig(atmosConfig *schema.AtmosConfiguration) *describeConfigExec {
	return &describeConfigExec{
		atmosConfig:           atmosConfig,
		pageCreator:           pager.New(),
		printOrWriteToFile:    printOrWriteToFile,
		IsTTYSupportForStdout: term.IsTTYSupportForStdout,
	}
}

// ExecuteDescribeConfigCmd executes `describe config` command.
func (d *describeConfigExec) ExecuteDescribeConfigCmd(query, format, output string) error {
	defer perf.Track(nil, "exec.DescribeConfigExec.ExecuteDescribeConfigCmd")()

	// The query result is untyped display data (a subtree, scalar, or list),
	// so it must not be coerced back into the AtmosConfiguration struct.
	var res any = d.atmosConfig
	var err error
	if query != "" {
		res, err = atmosYaml.EvaluateYqExpressionWithSources(d.atmosConfig, d.atmosConfig, query)
		if err != nil {
			return err
		}
	}

	if d.atmosConfig.Settings.Terminal.IsPagerEnabled() {
		err = d.viewConfig(format, res)
		switch err.(type) {
		case DescribeConfigFormatError:
			return err
		case nil:
			return nil
		default:
			log.Debug("Failed to use pager")
		}
	}
	return d.printOrWriteToFile(d.atmosConfig, format, output, res)
}

// viewConfig renders the (possibly query-filtered) config data in the pager.
// The data is untyped because a `--query` result can be a subtree, scalar, or list.
func (d *describeConfigExec) viewConfig(format string, data any) error {
	if !d.IsTTYSupportForStdout() {
		return ErrTTYNotSupported
	}
	var content string
	var err error
	switch format {
	case "yaml":
		content, err = u.GetHighlightedYAML(d.atmosConfig, data)
		if err != nil {
			return err
		}
	case "json":
		content, err = u.GetHighlightedJSON(d.atmosConfig, data)
		if err != nil {
			return err
		}
	default:
		return DescribeConfigFormatError{
			format,
		}
	}
	if err := d.pageCreator.Run(describeConfigTitle, content); err != nil {
		return err
	}
	return nil
}
