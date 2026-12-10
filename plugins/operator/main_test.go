package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"google.golang.org/grpc"

	"github.com/cloudposse/atmos/operator"
	pluginv1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

type captureStream struct {
	grpc.ServerStreamingServer[pluginv1.CommandEvent]
	stdout, stderr bytes.Buffer
	exit           *pluginv1.CommandExit
}

func (*captureStream) Context() context.Context { return context.Background() }

func (s *captureStream) Send(event *pluginv1.CommandEvent) error {
	if s.exit != nil {
		return errors.New("event after exit")
	}
	if len(event.GetStdout()) > 64<<10 || len(event.GetStderr()) > 64<<10 {
		return errors.New("oversized stream event")
	}
	s.stdout.Write(event.GetStdout())
	s.stderr.Write(event.GetStderr())
	s.exit = event.GetExit()
	return nil
}

func TestInstalledCommandContract(t *testing.T) {
	if description().GetPluginVersion() != operator.Version {
		t.Fatal("controller and plugin versions differ")
	}
	for _, tc := range []struct {
		name   string
		args   []string
		code   uint32
		output string
	}{
		{"help", []string{"install", "--help"}, 0, operator.Image},
		{"comparison error", []string{"install", "--diff", "--kubeconfig", t.TempDir() + "/missing"}, 2, "missing"},
		{"usage error", []string{"delete"}, 1, "accepts 1 arg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stream captureStream
			err := (&commands{}).Run(&pluginv1.CommandRequest{Name: "operator", Arguments: tc.args}, &stream)
			if err != nil || stream.exit == nil || stream.exit.Code != tc.code {
				t.Fatalf("exit %v, error %v", stream.exit, err)
			}
			output := &stream.stdout
			if tc.code != 0 {
				output = &stream.stderr
			}
			if !bytes.Contains(output.Bytes(), []byte(tc.output)) {
				t.Fatalf("unexpected output %q", output.String())
			}
		})
	}
}

func TestCallerKubeconfigAndSummaryPaths(t *testing.T) {
	dir := t.TempDir()
	absolute := filepath.Join(dir, "other")
	rules := loadingRules(dir, "override", "base"+string(os.PathListSeparator)+absolute+string(os.PathListSeparator)+"base")
	if rules.ExplicitPath != filepath.Join(dir, "override") || !slices.Equal(rules.Precedence, []string{filepath.Join(dir, "base"), absolute}) {
		t.Fatalf("kubeconfig selection: explicit %q precedence %v", rules.ExplicitPath, rules.Precedence)
	}
	group := operatorCommand(dir, map[string]string{"GITHUB_STEP_SUMMARY": "plan.md"})
	preview, _, err := group.Find([]string{"branch-plan"})
	if err != nil || callerPath(dir, preview.Flags().Lookup("summary-file").DefValue) != filepath.Join(dir, "plan.md") {
		t.Fatalf("branch-plan summary flag: %v", err)
	}
	if group.PersistentFlags().Lookup("summary-file") != nil {
		t.Fatal("only branch-plan writes a summary")
	}
}
