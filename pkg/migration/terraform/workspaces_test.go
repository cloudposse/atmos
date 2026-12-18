package terraform

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

func workspaceInventory() *Inventory {
	return &Inventory{Report: protocol.Report{Units: []protocol.Unit{
		{Kind: "workspaces", ID: "ws-a", Name: "app-east", Revision: "sv-a", Tags: []string{"dev", "green"}},
		{Kind: "workspaces", ID: "ws-b", Name: "app-west", Revision: "sv-b", Tags: []string{"dev"}},
		{Kind: "workspaces", ID: "ws-c", Name: "new", NoState: true},
	}}}
}

func TestWorkspaceScopesAndKeys(t *testing.T) {
	i := workspaceInventory()
	d := Destination{Backend: "s3", Bucket: "state", Region: "us-east-1", Engine: "terraform", KeyTemplate: "live/{workspace}/terraform.tfstate", Workspace: "{workspace}", WorkspacePrefix: "teams", Final: true}
	s := Selection{Workspaces: Filter{All: true}, Include: []string{"app-*"}, Exclude: []string{"*-west"}, Tags: []string{"dev", "green"}}
	p, err := i.MetadataPreview(&s, &d)
	require.NoError(t, err)
	require.Len(t, p.Targets, 1)
	require.Equal(t, "teams/app-east/live/app-east/terraform.tfstate", p.Targets[0].Key)
	require.Equal(t, "live/app-east/terraform.tfstate", p.Targets[0].BackendKey)
	require.True(t, p.MetadataOnly)
	require.Empty(t, p.Digest)
	s = Selection{Workspaces: Filter{All: true}}
	p, err = i.MetadataPreview(&s, &d)
	require.NoError(t, err)
	require.Equal(t, []string{"ws-c"}, p.NoState)
	d.Workspace = ""
	d.KeyTemplate = "same"
	_, err = i.MetadataPreview(&s, &d)
	require.ErrorIs(t, err, ErrCollision)
	for _, key := range []string{"../escape", "/absolute", "a//b", "a/./x", "{untrusted}", "foo\\bar", "a/%2e%2e/x"} {
		d.KeyTemplate = key
		_, err = i.MetadataPreview(&s, &d)
		require.ErrorIs(t, err, ErrTarget)
	}
}

func TestHistoryCollisions(t *testing.T) {
	s := adoption.Selection{Kind: "workspaces", ID: "ws-a", Name: "east", Revision: "sv-new"}
	p := Plan{Destination: Destination{Backend: "s3", KeyTemplate: "history/ws-a/sv-old.tfstate", History: true}, Targets: []Target{
		{Selection: s, Method: snapshotMethod},
		{Selection: s, Method: archiveMethod, State: &adoption.StateVersion{ID: "sv-old"}},
	}}
	require.ErrorIs(t, p.render(), ErrCollision)
}

func TestBatchRetryAndIdentity(t *testing.T) {
	i := workspaceInventory()
	s := Selection{Workspaces: Filter{All: true}, Parallel: 2}
	d := Destination{Backend: "local", Engine: "terraform"}
	fetch := func(_ context.Context, q *adoption.Request) (*adoption.Evidence, error) {
		if q.Selection.ID == "ws-b" {
			return &adoption.Evidence{Problem: "rate-limited"}, nil
		}
		return &adoption.Evidence{Revision: q.Selection.Revision, Digest: strings.Repeat("a", 64), State: &adoption.StateVersion{ID: q.Selection.Revision}, Identity: "unverifiable"}, nil
	}
	p, err := i.Preview(t.Context(), "demo", &s, &d, fetch)
	require.ErrorIs(t, err, ErrLimited)
	require.Equal(t, []string{"ws-b"}, p.Failed)
	require.Empty(t, p.Digest)
	s.Retry = p.Failed
	p, err = i.Preview(t.Context(), "demo", &s, &d, func(ctx context.Context, q *adoption.Request) (*adoption.Evidence, error) {
		if q.Selection.ID != "ws-b" {
			return nil, errors.New("scope widened")
		}
		return &adoption.Evidence{Revision: q.Selection.Revision, Digest: strings.Repeat("b", 64), State: &adoption.StateVersion{ID: q.Selection.Revision}, Identity: "unverifiable"}, ctx.Err()
	})
	require.NoError(t, err)
	require.Len(t, p.Targets, 1)
	require.ErrorIs(t, p.Execute(t.Context(), &Run{Approve: p.Digest}), ErrIdentity)
	s.Retry = []string{"unknown"}
	_, err = i.Preview(t.Context(), "demo", &s, &d, fetch)
	require.ErrorIs(t, err, ErrSelection)
}

func TestRetainedLockScope(t *testing.T) {
	p := Plan{Digest: "batch", Endpoint: "source.invalid", Destination: Destination{Bucket: "dest"}}
	target := Target{Selection: adoption.Selection{ID: "ws-a", Revision: "sv-1"}}
	name := p.lockPath(&target)
	p.Digest = "retry"
	require.Equal(t, name, p.lockPath(&target))
	target.Selection.Revision = "sv-2"
	require.NotEqual(t, name, p.lockPath(&target))
	target.Selection.Revision = "sv-1"
	p.Endpoint = "other.invalid"
	require.NotEqual(t, name, p.lockPath(&target))
}

func TestOversizeSource(t *testing.T) {
	fetch := func(context.Context, *adoption.Request) (*adoption.Evidence, error) {
		return &adoption.Evidence{Problem: "payload-too-large"}, nil
	}
	p, err := workspaceInventory().Preview(t.Context(), "demo", &Selection{Workspaces: Filter{IDs: []string{"ws-a"}}}, &Destination{Backend: "local", Engine: "terraform"}, fetch)
	require.ErrorIs(t, err, ErrTooLarge)
	require.Empty(t, p.Digest)
	_, err = p.refresh(t.Context(), &Run{Fetch: fetch}, &Target{}, true)
	require.ErrorIs(t, err, ErrTooLarge)
	oversized := func(context.Context, *adoption.Request) (*adoption.Evidence, error) {
		return &adoption.Evidence{Snapshot: make([]byte, (16<<20)+1)}, nil
	}
	_, err = p.refresh(t.Context(), &Run{Fetch: oversized}, &Target{}, true)
	require.ErrorIs(t, err, ErrTooLarge)
}

func TestPhysicalKeyLimits(t *testing.T) {
	for _, workspace := range []string{"", "default", "prod"} {
		d := Destination{Backend: s3Backend, Engine: "terraform", Bucket: "bucket", Region: "region", Workspace: workspace, KeyTemplate: strings.Repeat("x", 1000)}
		_, err := workspaceInventory().MetadataPreview(&Selection{Workspaces: Filter{IDs: []string{"ws-a"}}}, &d)
		require.ErrorIs(t, err, ErrTarget)
		d.KeyTemplate = strings.Repeat("x", 970)
		_, err = workspaceInventory().MetadataPreview(&Selection{Workspaces: Filter{IDs: []string{"ws-a"}}}, &d)
		require.NoError(t, err)
	}
	p := Plan{Destination: Destination{Backend: s3Backend, HistoryPrefix: strings.Repeat("x", 990)}}
	target := Target{Selection: adoption.Selection{Kind: workspaceUnit, ID: "ws-a"}, Method: archiveMethod, State: &adoption.StateVersion{ID: "sv-old"}}
	require.ErrorIs(t, p.reserve(&target, map[string]bool{}), ErrTarget)
}

func TestRetryResolvesEachIDOnce(t *testing.T) {
	units := []adoption.Selection{{Kind: workspaceUnit, ID: "same"}, {Kind: "stack-deployments", ID: "same"}, {ID: "unique"}}
	for _, ids := range [][]string{{"same", "absent"}, {"same"}, {"unique", "unique"}, {"absent"}} {
		s := Selection{Retry: ids}
		_, _, err := s.narrow(units)
		require.ErrorIs(t, err, ErrSelection)
		require.ErrorContains(t, err, "--retry-unit")
	}
	s := Selection{Retry: []string{"unique"}}
	got, _, err := s.narrow(units)
	require.NoError(t, err)
	require.Equal(t, units[2:], got)
}
