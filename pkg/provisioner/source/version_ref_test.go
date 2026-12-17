package source

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestUsesGitRef(t *testing.T) {
	tests := []struct {
		name string
		uri  string
		want bool
	}{
		{name: "github shorthand", uri: "github.com/cloudposse/terraform-aws-components//modules/vpc", want: true},
		{name: "forced git getter", uri: "git::https://example.com/org/repo.git//modules/vpc", want: true},
		{name: "ssh scheme", uri: "ssh://git@example.com/org/repo.git", want: true},
		{name: "git scheme", uri: "git://example.com/org/repo.git", want: true},
		{name: "scp style", uri: "git@github.com:org/repo.git", want: true},
		{name: "https github repo", uri: "https://github.com/org/repo.git", want: true},
		{name: "shorthand repo name with archive substring", uri: "github.com/org/repo.tar-tools.git", want: true},
		{name: "https repo name with archive substring", uri: "https://github.com/org/repo.tar-tools.git", want: true},
		{name: "https repo with subdirectory", uri: "https://github.com/org/repo.git//modules/vpc", want: true},
		{name: "shorthand repo with subdirectory", uri: "github.com/org/repo.git//modules/vpc?ref=main", want: true},
		{name: "archive under a .git path segment", uri: "https://downloads.example.com/packages.git/module.tar.gz", want: false},
		{name: "enterprise host shorthand", uri: "github.example.com/org/repo//modules/vpc", want: true},
		{name: "forced s3 getter", uri: "s3::https://s3.amazonaws.com/bucket/module.zip", want: false},
		{name: "forced gcs getter", uri: "gcs::https://www.googleapis.com/storage/v1/bucket/module.zip", want: false},
		{name: "forced http getter", uri: "http::https://example.com/module", want: false},
		{name: "s3 scheme", uri: "s3://bucket/module", want: false},
		{name: "gcs scheme", uri: "gs://bucket/module", want: false},
		{name: "oci scheme", uri: "oci://ghcr.io/org/module:v1", want: false},
		{name: "file scheme", uri: "file:///tmp/module", want: false},
		{name: "https archive", uri: "https://example.com/module.tar.gz", want: false},
		{name: "github release asset", uri: "https://github.com/org/repo/releases/download/v1/module.zip", want: false},
		{name: "https non-git page", uri: "https://example.com/modules/vpc", want: false},
		{name: "s3 host shorthand", uri: "bucket.s3.amazonaws.com/module.zip", want: false},
		{name: "gcs host shorthand", uri: "www.googleapis.com/storage/v1/bucket/module", want: false},
		{name: "archive shorthand", uri: "example.com/module.zip", want: false},
		{name: "relative local path", uri: "./components/vpc", want: false},
		{name: "parent local path", uri: "../modules/vpc", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, usesGitRef(tt.uri))
		})
	}
}

func TestResolveSourceURIAppendsRefOnlyForGitSources(t *testing.T) {
	tests := []struct {
		name     string
		uri      string
		expected string
	}{
		{name: "git source gets ref", uri: "git::https://example.com/org/repo.git", expected: "git::https://example.com/org/repo.git?ref=v1.2.3"},
		{name: "s3 source unchanged", uri: "s3::https://s3.amazonaws.com/bucket/module.zip", expected: "s3::https://s3.amazonaws.com/bucket/module.zip"},
		{name: "http archive unchanged", uri: "https://example.com/module-v1.2.3.tar.gz", expected: "https://example.com/module-v1.2.3.tar.gz"},
		{name: "oci source unchanged", uri: "oci://ghcr.io/org/module:v1.2.3", expected: "oci://ghcr.io/org/module:v1.2.3"},
		{name: "local source unchanged", uri: "./components/vpc", expected: "./components/vpc"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveSourceURI(&schema.VendorComponentSource{Uri: tt.uri, Version: "v1.2.3"})
			assert.Equal(t, tt.expected, got)
		})
	}
}
