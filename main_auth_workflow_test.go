package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestGitLabWorkflowCredentialFiles exercises real workflow launches against local STS.
func TestGitLabWorkflowCredentialFiles(t *testing.T) {
	switch os.Getenv(authExecSignalHelperEnv) {
	case "parent":
		t.Setenv(authExecSignalHelperEnv, "workflow-step")
		os.Args = []string{"atmos", "workflow", "check", "--file", filepath.Join(os.Getenv(authExecSignalDirEnv), "workflow.yaml")}
		main()
		return
	case "workflow-step":
		if os.Getenv(authSignalCommandEnv) == "workflow-signal" {
			runAuthExecSignalChild(t)
			return
		}
		recordWorkflowFiles(t)
		return
	}
	for _, mode := range []string{"shell", "failure", "inherited", "exec", "interrupted"} {
		t.Run(mode, func(t *testing.T) { runGitLabWorkflow(t, mode) })
	}
}

// Record paths only and verify both files are readable during the step.
func recordWorkflowFiles(t *testing.T) {
	t.Helper()
	ready := authExecSignalReady{
		PrivateDir:      os.Getenv(authExecSignalScopeEnv),
		CredentialsFile: os.Getenv("AWS_SHARED_CREDENTIALS_FILE"),
		ConfigFile:      os.Getenv("AWS_CONFIG_FILE"),
	}
	require.FileExists(t, ready.CredentialsFile)
	require.FileExists(t, ready.ConfigFile)
	data, err := json.Marshal(ready)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(os.Getenv(authExecSignalDirEnv), "paths"), data, 0o600))
	if os.Getenv(authExecSignalIgnoreEnv) == "true" {
		// Hold this step open until the workflow is interrupted.
		require.Eventually(t, func() bool {
			_, err := os.Stat(ready.PrivateDir)
			return os.IsNotExist(err)
		}, authExecSignalWait, 10*time.Millisecond)
	}
	if os.Getenv(authExecSignalExitEnv) == "1" {
		t.Fail()
	}
}

func runGitLabWorkflow(t *testing.T, mode string) {
	t.Helper()
	if mode == "interrupted" && runtime.GOOS == "windows" {
		t.Skip("parent-only SIGTERM requires Unix")
	}
	parent := t.TempDir()
	exitCode := 0
	if mode == "failure" {
		exitCode = 1
	}
	dir, process, requests := startAuthExecSignalProcess(t, exitCode, mode == "interrupted", func(cmd *exec.Cmd) {
		cmd.Args = []string{cmd.Path, "-test.run=^TestGitLabWorkflowCredentialFiles$"}
		if mode == "inherited" {
			cmd.Env = append(cmd.Env, authExecSignalScopeEnv+"="+parent)
		}
		stepType := "shell"
		if mode == "exec" {
			stepType = "exec"
		}
		manifest := fmt.Sprintf(`workflows:
  check:
    steps:
      - name: check
        type: %s
        identity: runner
        command: |
          "%s" -test.run=^TestGitLabWorkflowCredentialFiles$
`, stepType, cmd.Path)
		require.NoError(t, os.WriteFile(filepath.Join(cmd.Dir, "workflow.yaml"), []byte(manifest), 0o600))
	})
	if mode == "interrupted" {
		awaitAuthExecSignalFile(t, filepath.Join(dir, "paths"), process)
		require.NoError(t, process.command.Process.Signal(syscall.SIGTERM))
		exitCode = 143
	}
	waitAuthExecSignalProcess(t, process, exitCode)
	require.EqualValues(t, 1, requests.Load())
	data, err := os.ReadFile(filepath.Join(dir, "paths"))
	require.NoError(t, err)
	var ready authExecSignalReady
	require.NoError(t, json.Unmarshal(data, &ready))
	if mode == "inherited" {
		require.Equal(t, parent, ready.PrivateDir)
		assertAuthExecSignalFiles(t, ready)
		return
	}
	require.NotEmpty(t, ready.PrivateDir)
	require.Equal(t, filepath.Join(dir, "tmp"), filepath.Dir(ready.PrivateDir))
	require.NoDirExists(t, ready.PrivateDir)
	require.NoFileExists(t, ready.CredentialsFile)
	require.NoFileExists(t, ready.ConfigFile)
}
