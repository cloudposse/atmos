package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	atmosgit "github.com/cloudposse/atmos/pkg/git"
)

func TestStagedSnapshotProgressIsIndeterminate(t *testing.T) {
	root := newRepo(t)
	mustWrite(t, filepath.Join(root, "file.txt"), "indexed\n")
	git(t, root, "add", ".")

	var updates []Progress
	box, err := Open(t.Context(), Options{Directory: root, Scope: "staged", OnProgress: func(p Progress) {
		updates = append(updates, p)
	}})
	require.NoError(t, err)
	defer box.Close()

	require.Contains(t, updates, Progress{Phase: "Preparing staged snapshot · tracked paths: 1"})
	require.Contains(t, updates, Progress{Phase: "Preserving file timestamps", Completed: 1, Total: 1})
}

func TestStagedSnapshotReportsCompletedBatches(t *testing.T) {
	root := newRepo(t)
	for i := range 1024 {
		mustWrite(t, filepath.Join(root, fmt.Sprintf("file-%04d.txt", i)), "unchanged\n")
	}
	oddPath := "-staged file.txt"
	if runtime.GOOS != "windows" {
		oddPath = "-staged\tfile\n.txt"
	}
	mustWrite(t, filepath.Join(root, oddPath), "initial\n")
	commit(t, root)
	mustWrite(t, filepath.Join(root, oddPath), "staged\n")
	git(t, root, "add", "--", oddPath)
	mustWrite(t, filepath.Join(root, oddPath), "unstaged\n")

	var selected []string
	var completed []int
	box, err := Open(t.Context(), Options{
		Directory: root, Scope: "staged", MeasureStagedCheckout: true,
		OnStagedSelection: func(paths []string) { selected = paths },
		OnProgress: func(p Progress) {
			if p.Phase == StagedCheckoutPhase {
				require.Equal(t, 1025, p.Total)
				completed = append(completed, p.Completed)
			}
		},
	})
	require.NoError(t, err)
	defer box.Close()
	require.Equal(t, []string{oddPath}, selected)
	require.Equal(t, []int{0, 1024, 1025}, completed)
	for path, want := range map[string]string{oddPath: "staged\n", "file-1023.txt": "unchanged\n"} {
		data, readErr := os.ReadFile(filepath.Join(box.Path, path))
		require.NoError(t, readErr)
		require.Equal(t, want, string(data))
	}
	require.Equal(t, "staged\n", git(t, root, "show", ":"+oddPath))
}

func TestSmallStagedSnapshotReportsCompletion(t *testing.T) {
	root := newRepo(t)
	mustWrite(t, filepath.Join(root, "file.txt"), "staged\n")
	git(t, root, "add", ".")

	var completed []int
	box, err := Open(t.Context(), Options{
		Directory: root, Scope: "staged", MeasureStagedCheckout: true,
		OnProgress: func(p Progress) {
			if p.Phase == StagedCheckoutPhase {
				require.Equal(t, 1, p.Total)
				completed = append(completed, p.Completed)
			}
		},
	})
	require.NoError(t, err)
	defer box.Close()
	require.Equal(t, []int{0, 1}, completed)
	data, err := os.ReadFile(filepath.Join(box.Path, "file.txt"))
	require.NoError(t, err)
	require.Equal(t, "staged\n", string(data))
}

func TestStagedCheckoutOnlyCountsSuccessfulGitCalls(t *testing.T) {
	for _, tc := range []struct {
		name     string
		total    int
		failCall int
		args     []string
		want     []int
	}{
		{"bulk", 1, 1, []string{"checkout-index", "--all", "--force"}, []int{0}},
		{"second batch", 1025, 2, []string{"checkout-index", "--force", "-z", "--stdin"}, []int{0, 1024}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := make([]string, tc.total)
			for i := range entries {
				entries[i] = fmt.Sprintf("100644 oid 0\tfile-%04d", i)
			}
			failure := errors.New("checkout failed")
			var calls int
			var completed []int
			runner := plumbingRunner(func(_ context.Context, _ string, args []string, _ *atmosgit.RunOptions) (atmosgit.RunResult, error) {
				require.Equal(t, tc.args, args)
				calls++
				if calls == tc.failCall {
					return atmosgit.RunResult{}, failure
				}
				return atmosgit.RunResult{}, nil
			})
			ctx := context.WithValue(t.Context(), servicesKey{}, gitServices{
				runner: runner, measureStagedCheckout: true,
				progress: func(p Progress) {
					require.Equal(t, tc.total, p.Total)
					completed = append(completed, p.Completed)
				},
			})
			require.ErrorIs(t, checkoutStagedIndex(ctx, t.TempDir(), entries), failure)
			require.Equal(t, tc.failCall, calls)
			require.Equal(t, tc.want, completed)
		})
	}
}

func TestWorkingCopyProgressAndCancellation(t *testing.T) {
	for _, cancelCopy := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "cancel"}[cancelCopy], func(t *testing.T) {
			root := newRepo(t)
			path := filepath.Join(root, "file.txt")
			mustWrite(t, path, "indexed\n")
			git(t, root, "add", ".")
			before := git(t, root, "ls-files", "--stage")
			mustWrite(t, path, "working\n")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var updates []Progress
			box, err := Open(ctx, Options{Directory: root, Scope: "all", OnProgress: func(p Progress) {
				updates = append(updates, p)
				if cancelCopy && p.Phase == "Copying working files" {
					cancel()
				}
			}})
			if cancelCopy {
				require.ErrorIs(t, err, context.Canceled)
				require.Nil(t, box)
			} else {
				require.NoError(t, err)
				defer box.Close()
				data, readErr := os.ReadFile(filepath.Join(box.Path, "file.txt"))
				require.NoError(t, readErr)
				require.Equal(t, "working\n", string(data))
				require.Contains(t, updates, Progress{Phase: "Copying working files", Completed: 1, Total: 1})
			}
			require.NotEmpty(t, updates)
			require.Equal(t, "Selecting files for isolated checks", updates[0].Phase)
			for _, p := range updates {
				require.False(t, strings.HasPrefix(p.Phase, StagedCheckoutPhase), "working copies must not first check out index blobs")
			}
			require.Equal(t, before, git(t, root, "ls-files", "--stage"))
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "working\n", string(data))
		})
	}
}
