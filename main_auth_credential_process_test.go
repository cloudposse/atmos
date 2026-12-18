package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Both credential-process entry points must return the session without leaving
// a second copy in shared storage. An enclosing invocation still owns its files.
func TestGitLabCredentialProcessFiles(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"aws", []string{"aws", "credential-process", "--identity=runner"}},
		{"env", []string{"auth", "env", "--format=credential-process", "--identity=runner"}},
	} {
		for _, scope := range []string{"standalone", "inherited"} {
			t.Run(tc.name+"/"+scope, func(t *testing.T) {
				dir := t.TempDir()
				requests := serveAuthExecSignalSTS(t, dir)
				binary, err := os.Executable()
				require.NoError(t, err)
				command := exec.CommandContext(t.Context(), binary, tc.args...)
				command.Dir = dir
				command.Env = append(authExecSignalEnvironment(t, dir, 0, false), envRunMain+"=1")
				parent := t.TempDir()
				if scope == "inherited" {
					command.Env = append(command.Env, authExecSignalScopeEnv+"="+parent)
				}
				output, err := command.Output()
				require.NoError(t, err)
				require.EqualValues(t, 1, requests.Load())
				var doc struct {
					Version      int
					SessionToken string
				}
				require.NoError(t, json.Unmarshal(output, &doc))
				require.Equal(t, 1, doc.Version)
				require.NotEmpty(t, doc.SessionToken)

				for _, file := range []string{"credentials", "config"} {
					rel := filepath.Join("gitlab-signal-test", "aws", "gitlab", file)
					require.NoFileExists(t, filepath.Join(dir, "config", "atmos", rel))
					if scope == "inherited" {
						require.FileExists(t, filepath.Join(parent, rel))
					}
				}
			})
		}
	}
}
