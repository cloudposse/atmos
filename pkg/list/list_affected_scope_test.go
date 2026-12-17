package list

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestValidateAffectedOptions(t *testing.T) {
	tests := []struct {
		name    string
		opts    AffectedCommandOptions
		wantErr error
	}{
		{name: "no options", opts: AffectedCommandOptions{}},
		{name: "repo path alone", opts: AffectedCommandOptions{RepoPath: "/tmp/target"}},
		{name: "ref alone", opts: AffectedCommandOptions{Ref: "refs/heads/main"}},
		{name: "repo path with ref", opts: AffectedCommandOptions{RepoPath: "/tmp/target", Ref: "refs/heads/main"}, wantErr: e.ErrRepoPathConflict},
		{name: "repo path with sha", opts: AffectedCommandOptions{RepoPath: "/tmp/target", SHA: "abc123"}, wantErr: e.ErrRepoPathConflict},
		{name: "repo path with ssh key", opts: AffectedCommandOptions{RepoPath: "/tmp/target", SSHKeyPath: "/tmp/key"}, wantErr: e.ErrRepoPathConflict},
		{name: "repo path with ssh key password", opts: AffectedCommandOptions{RepoPath: "/tmp/target", SSHKeyPassword: "secret"}, wantErr: e.ErrRepoPathConflict},
		{name: "valid stack glob", opts: AffectedCommandOptions{Stack: "plat-*-prod"}},
		{name: "invalid stack glob", opts: AffectedCommandOptions{Stack: "plat-[prod"}, wantErr: errUtils.ErrInvalidFlag},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateAffectedOptions(&tc.opts)
			if tc.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func TestExecuteListAffectedCmd_RejectsRepoPathWithRef(t *testing.T) {
	// The conflict is reported before any configuration is loaded.
	err := ExecuteListAffectedCmd(&AffectedCommandOptions{RepoPath: "/tmp/target", Ref: "refs/heads/main"})
	require.ErrorIs(t, err, e.ErrRepoPathConflict)
}

func TestAffectedStackScope(t *testing.T) {
	tests := []struct {
		stack       string
		wantExact   string
		wantPattern string
	}{
		{stack: "", wantExact: "", wantPattern: ""},
		{stack: "plat-ue2-prod", wantExact: "plat-ue2-prod", wantPattern: ""},
		{stack: "plat-*-prod", wantExact: "", wantPattern: "plat-*-prod"},
		{stack: "plat-ue?-prod", wantExact: "", wantPattern: "plat-ue?-prod"},
		{stack: "plat-[a-z]*", wantExact: "", wantPattern: "plat-[a-z]*"},
	}

	for _, tc := range tests {
		t.Run(tc.stack, func(t *testing.T) {
			exact, pattern := affectedStackScope(tc.stack)
			assert.Equal(t, tc.wantExact, exact)
			assert.Equal(t, tc.wantPattern, pattern)
		})
	}
}

func TestFilterAffectedByStackPattern(t *testing.T) {
	affected := []schema.Affected{
		{Component: "vpc", Stack: "plat-ue2-prod"},
		{Component: "vpc", Stack: "plat-ue2-dev"},
		{Component: "eks", Stack: "plat-uw2-prod"},
	}

	t.Run("empty pattern keeps everything", func(t *testing.T) {
		result, err := filterAffectedByStackPattern(affected, "")
		require.NoError(t, err)
		assert.Equal(t, affected, result)
	})

	t.Run("glob keeps matching stacks", func(t *testing.T) {
		result, err := filterAffectedByStackPattern(affected, "plat-*-prod")
		require.NoError(t, err)
		require.Len(t, result, 2)
		assert.Equal(t, "plat-ue2-prod", result[0].Stack)
		assert.Equal(t, "plat-uw2-prod", result[1].Stack)
	})

	t.Run("glob without matches returns empty", func(t *testing.T) {
		result, err := filterAffectedByStackPattern(affected, "core-*")
		require.NoError(t, err)
		assert.Empty(t, result)
	})

	t.Run("invalid pattern returns error", func(t *testing.T) {
		_, err := filterAffectedByStackPattern(affected, "plat-[")
		require.ErrorIs(t, err, errUtils.ErrInvalidFlag)
	})
}

func TestPruneAffectedDependentsByStackPattern(t *testing.T) {
	newAffected := func() []schema.Affected {
		return []schema.Affected{
			{
				Component: "vpc",
				Stack:     "plat-ue2-prod",
				Dependents: []schema.Dependent{
					{
						Component: "eks",
						Stack:     "plat-ue2-prod",
						Dependents: []schema.Dependent{
							{Component: "app", Stack: "plat-ue2-dev"},
							{Component: "app", Stack: "plat-uw2-prod"},
						},
					},
					{
						Component:  "eks",
						Stack:      "plat-ue2-dev",
						Dependents: []schema.Dependent{{Component: "app", Stack: "plat-ue2-prod"}},
					},
				},
			},
		}
	}

	t.Run("empty pattern keeps everything", func(t *testing.T) {
		affected := newAffected()
		require.NoError(t, pruneAffectedDependentsByStackPattern(affected, ""))
		assert.Equal(t, newAffected(), affected)
	})

	t.Run("glob prunes non-matching dependents and their subtrees", func(t *testing.T) {
		affected := newAffected()
		require.NoError(t, pruneAffectedDependentsByStackPattern(affected, "plat-*-prod"))
		deps := affected[0].Dependents
		require.Len(t, deps, 1)
		assert.Equal(t, "plat-ue2-prod", deps[0].Stack)
		require.Len(t, deps[0].Dependents, 1)
		assert.Equal(t, "app", deps[0].Dependents[0].Component)
		assert.Equal(t, "plat-uw2-prod", deps[0].Dependents[0].Stack)
	})

	t.Run("invalid pattern returns error", func(t *testing.T) {
		require.ErrorIs(t, pruneAffectedDependentsByStackPattern(newAffected(), "plat-["), errUtils.ErrInvalidFlag)
	})
}
