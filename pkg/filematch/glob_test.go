package filematch

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestMatchFilesMultipleBraceGroups(t *testing.T) {
	tempDir := t.TempDir()
	t.Chdir(tempDir)

	files := []string{
		filepath.Join("stacks", "dev", "app.yaml"),
		filepath.Join("stacks", "dev", "app.yml"),
		filepath.Join("stacks", "prod", "app.yaml"),
		filepath.Join("stacks", "prod", "app.yml"),
		filepath.Join("stacks", "stage", "app.yaml"),
	}
	for _, file := range files {
		path := filepath.Join(tempDir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("failed to create directory: %v", err)
		}
		if err := os.WriteFile(path, []byte("test content"), 0o644); err != nil {
			t.Fatalf("failed to write file: %v", err)
		}
	}

	got, err := NewGlobMatcher().MatchFiles([]string{"stacks/{dev,prod}/**/*.{yaml,yml}"})
	if err != nil {
		t.Fatalf("MatchFiles() error = %v", err)
	}

	want := make([]string, 0, 4)
	for _, file := range files[:4] {
		want = append(want, filepath.Join(tempDir, file))
	}
	sort.Strings(got)
	sort.Strings(want)

	if len(got) != len(want) {
		t.Fatalf("MatchFiles() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("MatchFiles()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
