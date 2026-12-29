package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

func TestWorkspaceAccessPagination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Has("include") {
			t.Error("unexpected request")
		}
		switch r.URL.Path {
		case "/api/v2/workspaces/ws-a/relationships/remote-state-consumers":
			n := r.URL.Query().Get("page[number]")
			next := "null"
			if n == "1" {
				next = "2"
			}
			fmt.Fprintf(w, `{"data":[{"id":"ws-%s","type":"workspaces"}],"meta":{"pagination":{"current-page":%s,"total-pages":2,"next-page":%s}}}`, n, n, next)
		case "/api/v2/workspaces/ws-a/varsets":
			http.Error(w, "private", http.StatusForbidden)
		default:
			t.Error("read outside scope")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	r := reader{endpoint: server.URL, client: server.Client()}
	q := &adoption.Request{Selection: adoption.Selection{ID: "ws-a", Kind: workspaceKind}}
	ev, err := r.workspaceAccess(t.Context(), q)
	if err != nil || len(ev.Access.Consumers) != 2 || ev.Access.ConsumersIncomplete || !ev.Access.VariableSetsIncomplete {
		t.Fatalf("access: %+v, %v", ev, err)
	}
	q.IncludeSnapshot = true
	if _, err = r.workspaceAccess(t.Context(), q); err == nil {
		t.Fatal("accepted a snapshot request")
	}
}
