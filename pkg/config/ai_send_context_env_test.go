package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinel for the schema field this test reads.
var _ = schema.AISettings{SendContext: true}

func TestAISendContextEnvironmentBinding(t *testing.T) {
	tests := []struct {
		name string
		env  string
		file string
		want bool
	}{
		{name: "unset keeps the default off"},
		{name: "env turns sending on", env: "true", want: true},
		{name: "env false keeps it off", env: "false"},
		{name: "env false overrides the file", env: "false", file: "ai:\n  send_context: true\n"},
		{name: "env true overrides the file", env: "true", file: "ai:\n  send_context: false\n", want: true},
		{name: "file applies without env", file: "ai:\n  send_context: true\n", want: true},
		{name: "env 1 turns sending on", env: "1", want: true},
		{name: "legacy env yes turns sending on", env: "yes", want: true},
		{name: "legacy env YES turns sending on", env: "YES", want: true},
		{name: "legacy env no overrides the file", env: "no", file: "ai:\n  send_context: true\n"},
		{name: "unrecognized env value keeps it off", env: "maybe", file: "ai:\n  send_context: true\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte("base_path: ./\n"+test.file), 0o644))
			t.Chdir(dir)
			t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
			t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "false")
			t.Setenv("ATMOS_AI_SEND_CONTEXT", test.env)
			if test.env == "" {
				require.NoError(t, os.Unsetenv("ATMOS_AI_SEND_CONTEXT"))
			}

			atmosConfig, err := InitCliConfig(schema.ConfigAndStacksInfo{}, false)

			require.NoError(t, err)
			assert.Equal(t, test.want, atmosConfig.AI.SendContext)
		})
	}
}
