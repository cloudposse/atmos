package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// TestMergeFiles_FragmentUnsetRemovesAnEarlierFilesKey verifies that a fragment's !unset removes a key that an
// earlier --config file set, and that a later fragment or the selected file can set it again.
func TestMergeFiles_FragmentUnsetRemovesAnEarlierFilesKey(t *testing.T) {
	const earlier = "base_path: \".\"\nsettings:\n  terminal:\n    max_width: 141\n    pager: less\n"
	tests := []struct {
		name      string
		main      string
		fragments map[string]string
		want      any
	}{
		{
			name:      "a fragment removes the key",
			main:      "base_path: \".\"\n",
			fragments: map[string]string{"a.yaml": "settings:\n  terminal:\n    max_width: !unset\n"},
		},
		{
			name:      "a later fragment sets it again",
			main:      "base_path: \".\"\n",
			fragments: map[string]string{"a.yaml": "settings:\n  terminal:\n    max_width: !unset\n", "b.yaml": "settings:\n  terminal:\n    max_width: 90\n"},
			want:      90,
		},
		{
			name:      "the selected file sets it again",
			main:      "base_path: \".\"\nsettings:\n  terminal:\n    max_width: 100\n",
			fragments: map[string]string{"a.yaml": "settings:\n  terminal:\n    max_width: !unset\n"},
			want:      100,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := isolateCandidateEnv(t)
			t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
			t.Setenv("ATMOS_EDITION", "")
			first := writeFragmentProject(t, filepath.Join(root, "a"), earlier, "workflows:\n  base_path: w\n")
			second := writeFragmentProject(t, filepath.Join(root, "b"), tt.main, "workflows:\n  base_path: w\n")
			for name, content := range tt.fragments {
				require.NoError(t, os.WriteFile(filepath.Join(root, "b", "atmos.d", name), []byte(content), 0o600))
			}

			v := viper.New()
			v.SetConfigType("yaml")
			_, err := mergeFiles(v, []string{first, second})
			require.NoError(t, err)

			if tt.want == nil {
				assert.False(t, v.IsSet("settings.terminal.max_width"))
			} else {
				assert.Equal(t, tt.want, v.GetInt("settings.terminal.max_width"))
			}
			assert.Equal(t, "less", v.GetString("settings.terminal.pager"), "keys the fragments do not remove stay")
		})
	}
}

// TestMergeFiles_FragmentsFollowTheEffectiveEdition verifies that the fragments of a later --config file are
// selected with the edition that the merge makes effective: a literal pin cannot replace an earlier file's
// YAML-function pin, so the earlier pin still decides, while a later literal still replaces an earlier literal.
func TestMergeFiles_FragmentsFollowTheEffectiveEdition(t *testing.T) {
	const malformed = "settings: [unclosed\n"
	tests := []struct {
		name    string
		earlier string
		wantErr bool
	}{
		{name: "an earlier function pin before the transition still decides", earlier: "base_path: \".\"\nedition: !env OLD_PIN\n"},
		{name: "an earlier literal pin is replaced by the later literal", earlier: "base_path: \".\"\nedition: \"2026-12-13\"\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := isolateCandidateEnv(t)
			t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
			t.Setenv("ATMOS_EDITION", "")
			t.Setenv("OLD_PIN", "2026-12-13")
			first := writeFragmentProject(t, filepath.Join(root, "a"), tt.earlier, "workflows:\n  base_path: w\n")
			second := writeFragmentProject(t, filepath.Join(root, "b"), "edition: \"2026-12-14\"\n", malformed)

			v := viper.New()
			v.SetConfigType("yaml")
			_, err := mergeFiles(v, []string{first, second})
			if tt.wantErr {
				require.ErrorIs(t, err, errUtils.ErrMergeConfiguration)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "2026-12-13", v.GetString("edition"), "the earlier function pin is the effective edition")
		})
	}
}

// TestIsLiteralNode covers the edition entries that merge as ordinary values.
func TestIsLiteralNode(t *testing.T) {
	assert.True(t, isLiteralNode(topLevelEditionNode([]byte("edition: \"2026-12-14\"\n"))))
	assert.True(t, isLiteralNode(topLevelEditionNode([]byte("edition: 2026-12-14\n"))))
	assert.False(t, isLiteralNode(topLevelEditionNode([]byte("edition: !env PIN\n"))))
	assert.False(t, isLiteralNode(topLevelEditionNode([]byte("edition: ~\n"))))
	assert.False(t, isLiteralNode(topLevelEditionNode([]byte("edition: [a]\n"))))
	assert.False(t, isLiteralNode(nil))
}

// TestUnsetKeyPaths covers the paths a fragment unsets.
func TestUnsetKeyPaths(t *testing.T) {
	content := []byte("commands: !unset\nSettings:\n  terminal:\n    max_width: !unset\n  other: 1\nlogs: !unset\n")
	assert.Equal(t, []string{"settings.terminal.max_width", "logs"}, unsetKeyPaths(content))
	assert.Nil(t, unsetKeyPaths([]byte("settings: [unclosed\n")))
	assert.Empty(t, unsetKeyPaths([]byte("- a\n")))
}
