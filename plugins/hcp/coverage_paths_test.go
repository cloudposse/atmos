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
	"time"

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
	lock := workspaceLock{ID: q.Selection.ID}
	lock.Relationships.State.Data.ID = q.Selection.Revision
	lock.Relationships.Owner.Data.ID = "operator"
	if _, err := r.resolveLock(ctx, "", &lock, &q); !errors.Is(err, errScope) {
		t.Fatal("missing locked flag accepted")
	}
	locked := true
	lock.Attributes.Locked = &locked
	if owner, err := r.resolveLock(ctx, "", &lock, &q); err != nil || owner != "operator" {
		t.Fatalf("valid lock: owner %q, error %v", owner, err)
	}
	deployment := adoption.Selection{Kind: "stack-deployments", ID: "std-api", Name: "api", Parent: "st-dev", Revision: "sts-1"}
	if matchesState(&protocol.Report{Units: []protocol.Unit{{Kind: "stack-states", Name: "api", Parent: "st-dev"}}}, &deployment) {
		t.Fatal("ambiguous current marker accepted")
	}
}

func TestEvidenceResponseStatus(t *testing.T) {
	deployment := adoption.Selection{Kind: "stack-deployments", Revision: "sts-1"}
	for _, tc := range []struct {
		code      int
		malformed bool
		want      error
	}{
		{http.StatusOK, false, nil},
		{http.StatusForbidden, false, errScope},
		{http.StatusTooManyRequests, false, errRate},
		{http.StatusOK, true, errScope},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(tc.code)
			switch {
			case tc.malformed:
				fmt.Fprint(w, "invalid")
			case req.URL.Path == "/api/v2/state-versions/sv-1":
				fmt.Fprint(w, `{"data":{"id":"sv-1"}}`)
			case req.URL.Path == "/api/v2/stack-states/sts-1/description":
				fmt.Fprint(w, `{"format_version":"1","resource_instances":[{"component_instance_address":"component.api","address":"example.api"}]}`)
			}
		}))
		r := reader{endpoint: server.URL, client: server.Client()}
		version, versionErr := r.version(t.Context(), "sv-1")
		description, descriptionErr := r.fetch(t.Context(), &adoption.Request{Selection: deployment})
		server.Close()
		if !errors.Is(versionErr, tc.want) || !errors.Is(descriptionErr, tc.want) {
			t.Errorf("status %d malformed %t: version %v, description %v, want %v", tc.code, tc.malformed, versionErr, descriptionErr, tc.want)
		}
		if tc.want == nil && (version == nil || version.ID != "sv-1" || description == nil || len(description.Objects) != 1) {
			t.Fatal("valid response lost")
		}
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

func TestCancelDuringEvidenceDownload(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprint(w, "partial")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush: %v", err)
			return
		}
		cancel()
		select {
		case <-req.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("download remained active after cancellation")
		}
	}))
	defer server.Close()
	r := reader{endpoint: server.URL, client: server.Client()}
	if _, err := r.get(ctx, server.URL, true); !errors.Is(err, errScope) || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("in-flight cancellation: %v, context %v", err, ctx.Err())
	}
}

func TestDownloadFailureBoundaries(t *testing.T) {
	t.Chdir(t.TempDir())
	const snapshot = `{"serial":1,"lineage":"abc"}`
	for _, name := range []string{"snapshot.meta", "snapshot"} {
		if err := os.WriteFile(name, []byte(snapshot), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		status int
		after  bool
	}{
		{http.StatusOK, false}, {http.StatusOK, true}, {http.StatusTooManyRequests, false}, {http.StatusForbidden, false}, {http.StatusForbidden, true},
	} {
		var reads atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !tc.after && r.URL.Path == "/api/state-versions/sv-1/hosted_state" || tc.after && r.URL.Path == "/api/v2/state-versions/sv-1" && reads.Add(1) > 1 {
				w.WriteHeader(tc.status)
				if tc.after {
					fixture(w, r)
				} else {
					fmt.Fprint(w, snapshot)
				}
				return
			}
			fixture(w, r)
		}))
		q := workspaceRequest()
		value, err := readSelected(t.Context(), server.URL, "acme", "synthetic-read-token", &q)
		server.Close()
		if tc.status == http.StatusOK {
			if err != nil || value.(*adoption.Evidence).Identity != "serial-and-lineage" {
				t.Fatalf("valid download after=%t: %v", tc.after, err)
			}
		} else if tc.status == http.StatusTooManyRequests {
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
