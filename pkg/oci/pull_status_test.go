package oci

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestProcessImageKeepsTheChildManifestStatus checks that a failed fetch of a multi-platform
// image's platform manifest keeps the registry's typed error, so callers can read its HTTP status
// (the vendoring retry decides from it whether another attempt is worthwhile). 520 is a server
// error the registry client does not retry by itself, so the test sees the first response.
func TestProcessImageKeepsTheChildManifestStatus(t *testing.T) {
	child, err := random.Image(64, 1)
	require.NoError(t, err)
	childDigest, err := child.Digest()
	require.NoError(t, err)
	index := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{
		Add:        child,
		Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: "amd64"}},
	})

	upstream := registry.New()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/manifests/"+childDigest.String()) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(520)
			_, _ = w.Write([]byte(`{"errors":[{"code":"UNKNOWN","message":"busy"}]}`))
			return
		}
		upstream.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	ref, err := name.NewTag(strings.TrimPrefix(server.URL, "http://") + "/test/multi:latest")
	require.NoError(t, err)
	require.NoError(t, remote.WriteIndex(ref, index))

	err = ProcessImage(context.Background(), &schema.AtmosConfiguration{}, ref.String(), t.TempDir())
	require.ErrorIs(t, err, errUtils.ErrGetImageDescriptor)
	var registryErr *transport.Error
	require.True(t, errors.As(err, &registryErr), "the registry error must stay in the chain: %v", err)
	assert.Equal(t, 520, registryErr.StatusCode)
}
