package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

func TestAssociationReadBoundaries(t *testing.T) {
	for _, page := range []string{
		`{"data":[{"type":"varsets","id":"same"},{"type":"varsets","id":"same"}],"meta":{"pagination":{"current-page":1,"total-pages":1}}}`,
		`{"data":[],"meta":{"pagination":{"current-page":2,"total-pages":2}}}`,
		`{"data":[],"meta":{"pagination":{"current-page":1,"total-pages":3,"next-page":3}}}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, page) }))
		a := assessment{client: server.Client()}
		a.Endpoint = server.URL
		complete := a.readAssociations(t.Context(), "/workspaces/ws/varsets", "varsets", func(*resource) {})
		server.Close()
		if complete {
			t.Fatal("invalid association pagination reported as complete")
		}
	}
	server := httptest.NewServer(http.HandlerFunc(fixture))
	defer server.Close()
	q := workspaceRequest()
	q.Action = adoption.WorkspaceAccessAction
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	value, err := evidence(server.URL)(t.Context(), "acme", "synthetic-read-token", raw)
	if err != nil {
		t.Fatal(err)
	}
	access := value.(*adoption.Evidence).Access
	if access == nil || len(access.VariableSets) != 1 || access.VariableSets[0].ID != "varset-test" || access.VariableSets[0].Priority == nil || !*access.VariableSets[0].Priority {
		t.Fatalf("unexpected variable set metadata: %+v", access)
	}
}

func TestEvidenceTransportAndRevisionErrors(t *testing.T) {
	ctx := t.Context()
	r := reader{endpoint: "https://app.terraform.io"}
	for _, target := range []string{"https://user@app.terraform.io/state", "https://app.terraform.io/state#token", "https://%"} {
		if r.allowed(target, false) {
			t.Errorf("accepted unsafe URL %q", target)
		}
	}
	if sourceEndpoint(ctx, "") != "" || sourceEndpoint(ctx, "fixture") != "fixture" {
		t.Fatal("unexpected credential origin")
	}
	q := workspaceRequest()
	if matches(&protocol.Report{Gaps: []protocol.Gap{{Code: "workspaces-denied"}}, Units: []protocol.Unit{{Kind: workspaceKind, ID: q.Selection.ID, Name: q.Selection.Name, Parent: q.Selection.Parent, Revision: q.Selection.Revision}}}, &q.Selection) {
		t.Fatal("assessment with workspace gap matched")
	}
	q.Archive = q.Selection.Revision
	if err := r.workspace(ctx, &q, &adoption.Evidence{}); !errors.Is(err, errScope) {
		t.Fatal("current version accepted as archive")
	}
	if _, err := r.resolveLock(ctx, "", &workspaceLock{}, &q); !errors.Is(err, errScope) {
		t.Fatal("missing owner state accepted")
	}
	deployment := adoption.Selection{Kind: "stack-deployments", ID: "std-api", Name: "api", Parent: "st-dev", Revision: "sts-1"}
	if matchesState(&protocol.Report{Units: []protocol.Unit{{Kind: "stack-states", Name: "api", Parent: "st-dev"}}}, &deployment) {
		t.Fatal("ambiguous current marker accepted")
	}
	for _, code := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusOK} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code); fmt.Fprint(w, "invalid") }))
		r = reader{endpoint: server.URL, client: server.Client()}
		_, err := r.version(ctx, "sv-1")
		want := errScope
		if code == http.StatusTooManyRequests {
			want = errRate
		}
		if !errors.Is(err, want) {
			t.Errorf("version status %d: %v", code, err)
		}
		_, err = r.fetch(ctx, &adoption.Request{Selection: deployment})
		if !errors.Is(err, want) {
			t.Errorf("description status %d: %v", code, err)
		}
		server.Close()
	}
}

func TestCanceledEvidenceDownload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "snapshot") }))
	defer server.Close()
	r := reader{endpoint: server.URL, client: server.Client()}
	got, err := r.get(t.Context(), server.URL, true)
	if err != nil || string(got) != "snapshot" {
		t.Fatalf("live request: got %q, error %v", got, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.get(canceled, server.URL, true); !errors.Is(err, errScope) {
		t.Errorf("canceled request: %v", err)
	}
}

func TestDownloadFailureBoundaries(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"snapshot.meta", "snapshot"} {
		if err := os.WriteFile(name, []byte(`{"serial":1,"lineage":"abc"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		status int
		after  bool
	}{
		{http.StatusTooManyRequests, false}, {http.StatusForbidden, false}, {http.StatusForbidden, true},
	} {
		var reads atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !tc.after && r.URL.Path == "/api/state-versions/sv-1/hosted_state" || tc.after && r.URL.Path == "/api/v2/state-versions/sv-1" && reads.Add(1) > 1 {
				w.WriteHeader(tc.status)
				return
			}
			fixture(w, r)
		}))
		q := workspaceRequest()
		value, err := readSelected(t.Context(), server.URL, "acme", "synthetic-read-token", &q)
		server.Close()
		if tc.status == http.StatusTooManyRequests {
			if err != nil || value.(*adoption.Evidence).Problem != "rate-limited" {
				t.Fatalf("rate limit lost: %v", err)
			}
		} else if !errors.Is(err, errScope) {
			t.Fatalf("failed download accepted: %v", err)
		}
	}
}

func TestInvalidStatusAndRuntimeRedaction(t *testing.T) {
	a := assessment{}
	row := resource{ID: "sts-1", Type: "stack-states"}
	row.Attributes.Deployment = "blue"
	row.Attributes.Status = "do not expose"
	a.appendUnits([]resource{row}, row.Type, "stack")
	if len(a.Units) != 0 || len(a.Gaps) == 0 {
		t.Fatal("invalid status accepted")
	}
	row.Attributes.Version = "unsafe value"
	row.Attributes.Mode = "unsafe value"
	if a.configuration(&row) != nil {
		t.Fatal("invalid runtime metadata retained")
	}
}
