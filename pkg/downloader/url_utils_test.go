package downloader

import (
	"strings"
	"testing"
)

func TestMaskBasicAuth_WithUsernameAndPassword(t *testing.T) {
	input := "https://user:secret@github.com/path?query=1"
	expected := "https://***@github.com/path?query=1"
	masked, err := maskBasicAuth(input)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if masked != expected {
		t.Errorf("Expected masked URL %q, got %q", expected, masked)
	}
}

func TestMaskBasicAuth_WithUsernameOnly(t *testing.T) {
	input := "https://user@github.com/path"
	expected := "https://***@github.com/path"
	masked, err := maskBasicAuth(input)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if masked != expected {
		t.Errorf("Expected masked URL %q, got %q", expected, masked)
	}
}

func TestMaskBasicAuth_NoCredentials(t *testing.T) {
	input := "https://github.com/path"
	expected := "https://github.com/path"
	masked, err := maskBasicAuth(input)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if masked != expected {
		t.Errorf("Expected masked URL %q, got %q", expected, masked)
	}
}

func TestMaskBasicAuth_InvalidURL(t *testing.T) {
	input := "://invalid-url"
	_, err := maskBasicAuth(input)
	if err == nil {
		t.Errorf("Expected error for invalid URL, but got none")
	}
}

// fakeSSHKey is a fake go-getter sshkey value, built so it is not a key-like literal.
var fakeSSHKey = strings.Repeat("ab", 8)

func TestStripURLCredentials(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "forced git getter with token and query",
			in:   "git::https://x-access-token:secret-value@github.com/acme/infra.git?depth=1&ref=main",
			want: "git::https://github.com/acme/infra.git?depth=1&ref=main",
		},
		{
			name: "https with user and password",
			in:   "https://oauth2:secret-value@gitlab.com/acme/infra.git",
			want: "https://gitlab.com/acme/infra.git",
		},
		{
			name: "https with token as user name only",
			in:   "https://secret-value@github.com/acme/infra.git",
			want: "https://github.com/acme/infra.git",
		},
		{
			name: "subdirectory and port are kept",
			in:   "git::https://user:secret-value@ghes.example.com:8443/acme/infra.git//stacks/catalog?ref=v1",
			want: "git::https://ghes.example.com:8443/acme/infra.git//stacks/catalog?ref=v1",
		},
		{
			name: "no userinfo is unchanged",
			in:   "git::https://github.com/acme/infra.git?ref=main",
			want: "git::https://github.com/acme/infra.git?ref=main",
		},
		{
			name: "ssh user name without password is unchanged",
			in:   "git::ssh://git@github.com/acme/infra.git?ref=main",
			want: "git::ssh://git@github.com/acme/infra.git?ref=main",
		},
		{
			name: "ssh password is removed and user name kept",
			in:   "ssh://git:secret-value@github.com/acme/infra.git",
			want: "ssh://git@github.com/acme/infra.git",
		},
		{
			name: "git+ssh user name is kept",
			in:   "git::git+ssh://alice@github.com/acme/infra.git//stacks/a.yaml?ref=main",
			want: "git::git+ssh://alice@github.com/acme/infra.git//stacks/a.yaml?ref=main",
		},
		{
			name: "ssh+git password is removed and user name kept",
			in:   "ssh+git://bob:secret-value@github.com/acme/infra.git",
			want: "ssh+git://bob@github.com/acme/infra.git",
		},
		{
			name: "sshkey query parameter is removed",
			in:   "git::ssh://git@github.com/acme/infra.git?ref=main&sshkey=" + fakeSSHKey,
			want: "git::ssh://git@github.com/acme/infra.git?ref=main",
		},
		{
			name: "sshkey is removed without userinfo",
			in:   "git::https://github.com/acme/infra.git//stacks?sshkey=" + fakeSSHKey,
			want: "git::https://github.com/acme/infra.git//stacks",
		},
		{
			name: "sshkey is removed without reordering the other parameters",
			in:   "git::https://git.example.com/acme/infra.git?ref=main&sshkey=" + fakeSSHKey + "&depth=1",
			want: "git::https://git.example.com/acme/infra.git?ref=main&depth=1",
		},
		{
			name: "sshkey with an escaped name is removed",
			in:   "git::https://git.example.com/acme/infra.git?ref=main&ssh%6Bey=" + fakeSSHKey,
			want: "git::https://git.example.com/acme/infra.git?ref=main",
		},
		{
			name: "parameter that only starts with sshkey is kept",
			in:   "git::https://git.example.com/acme/infra.git?ref=main&sshkeys=1",
			want: "git::https://git.example.com/acme/infra.git?ref=main&sshkeys=1",
		},
		{
			name: "scp-like source is unchanged",
			in:   "git@github.com:acme/infra.git",
			want: "git@github.com:acme/infra.git",
		},
		{
			name: "oci source without userinfo is unchanged",
			in:   "oci://ghcr.io/acme/stacks:v1",
			want: "oci://ghcr.io/acme/stacks:v1",
		},
		{
			name: "invalid URL is unchanged",
			in:   "git::https://user:secret@host/%zz",
			want: "git::https://user:secret@host/%zz",
		},
		{
			name: "empty string",
			in:   "",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StripURLCredentials(tt.in); got != tt.want {
				t.Errorf("StripURLCredentials(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSplitForcedGetter(t *testing.T) {
	tests := []struct {
		in         string
		wantPrefix string
		wantRest   string
	}{
		{in: "git::https://github.com/acme/infra.git", wantPrefix: "git::", wantRest: "https://github.com/acme/infra.git"},
		{in: "s3::https://s3.amazonaws.com/bucket/key", wantPrefix: "s3::", wantRest: "https://s3.amazonaws.com/bucket/key"},
		{in: "https://github.com/acme/infra.git", wantPrefix: "", wantRest: "https://github.com/acme/infra.git"},
		{in: "::https://github.com/acme/infra.git", wantPrefix: "", wantRest: "::https://github.com/acme/infra.git"},
		{in: "https://host/a::b", wantPrefix: "", wantRest: "https://host/a::b"},
	}

	for _, tt := range tests {
		prefix, rest := splitForcedGetter(tt.in)
		if prefix != tt.wantPrefix || rest != tt.wantRest {
			t.Errorf("splitForcedGetter(%q) = (%q, %q), want (%q, %q)", tt.in, prefix, rest, tt.wantPrefix, tt.wantRest)
		}
	}
}
