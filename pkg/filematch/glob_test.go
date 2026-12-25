package filematch

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
)

func TestExpandBraces(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		pattern string
		want    []string
	}{
		{"no braces", "*.yaml", []string{"*.yaml"}},
		{"one group", "*.y{ml,aml}", []string{"*.yml", "*.yaml"}},
		{"two groups", "{a,b}/*.{x,y}", []string{"a/*.x", "a/*.y", "b/*.x", "b/*.y"}},
		{"nested group is expanded once", "{a,{b,c}}", []string{"a", "b", "c"}},
		{"nested group with affixes", "x{a,b{c,d}e}y", []string{"xay", "xbcey", "xbdey"}},
		{"deeply nested groups", "{a,{b,{c,{d,e}}}}", []string{"a", "b", "c", "d", "e"}},
		{"empty group", "a{}b", []string{"a{}b"}},
		{"unclosed group", "a{b,c", []string{"a{b,c"}},
		{"unclosed brace before a group", "a{b/{c,d}", []string{"a{b/c", "a{b/d"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := &defaultGlobCompiler{}
			if got := c.expandBraces(tt.pattern); !slices.Equal(got, tt.want) {
				t.Errorf("expandBraces(%q) = %q, want %q", tt.pattern, got, tt.want)
			}
		})
	}
}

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
