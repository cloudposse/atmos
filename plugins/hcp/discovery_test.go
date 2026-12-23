package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/sdk/api"
	"github.com/cloudposse/atmos/sdk/plugin"
)

// A test binary placed in a local plugin package serves only synthetic loopback data.
// This exercises the real SDK and Atmos host without an endpoint override in the shipped plugin.
func TestMain(m *testing.M) {
	if os.Getenv(plugin.Handshake.MagicCookieKey) == plugin.Handshake.MagicCookieValue {
		server := httptest.NewServer(http.HandlerFunc(fixture))
		// The logical origin stays stable across separate CLI invocations even
		// though each process owns a fresh random loopback port.
		plugin.Main(plugin.Config{Description: description(), Build: func(*api.Client) plugin.Services {
			return plugin.Services{Commands: &plugin.MigrationDiscovery{Name: "hcp", Evidence: evidence(server.URL), Discover: func(ctx context.Context, org, token string) (any, error) {
				report := discover(ctx, server.URL, token, org)
				report.Endpoint = "https://" + plugin.MigrationHost(ctx)
				return report, ctx.Err()
			}}}
		}})
		server.Close()
		return
	}
	os.Exit(m.Run())
}

func fixture(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/signed/") && r.Header.Get("Authorization") == "" {
		switch r.URL.Path {
		case "/signed/snapshot", "/signed/older", "/signed/snapshot-a":
			b, err := os.ReadFile(strings.TrimPrefix(r.URL.Path, "/signed/"))
			if err != nil {
				http.Error(w, "fixture unavailable", http.StatusNotFound)
				return
			}
			_, _ = w.Write(b)
		case "/signed/description":
			fmt.Fprint(w, `{"format_version":"1","resource_instances":[{"component_instance_address":"component.network","provider_name":"registry.terraform.io/hashicorp/time","address":"module.child[\"prod\"].module.clock.time_static.stamp[\"private\"]","values":{"id":"DO-NOT-INFER"}},{"component_instance_address":"component.network","provider_name":"registry.terraform.io/hashicorp/time","address":"module.child[\"dev\"].module.clock.time_static.stamp[\"private\"]","values":{"id":"DO-NOT-INFER"}},{"component_instance_address":"component.app","provider_name":"registry.terraform.io/hashicorp/random","address":"random_id.two[\"blue\"]"}]}`)
		default:
			http.Error(w, "unknown", http.StatusNotFound)
		}
		return
	}
	if hostedStateFixture(w, r) || workspaceFixture(w, r) {
		return
	}
	if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer synthetic-read-token" {
		http.Error(w, "private-error", http.StatusForbidden)
		return
	}
	data := ""
	current, next, total := 1, "null", 1
	switch r.URL.Path {
	case "/api/v2/stack-states/sts-1/description":
		http.Redirect(w, r, "http://"+r.Host+"/signed/description", http.StatusFound)
		return
	case "/api/v2/workspaces/ws-z/relationships/remote-state-consumers":
		data = `{"type":"workspaces","id":"ws-reader","attributes":{"name":"private-name"}}`
	case "/api/v2/workspaces/ws-z/varsets":
		data = `{"type":"varsets","id":"varset-test","attributes":{"priority":true,"global":false,"description":"secret-value"}}`
	case "/api/v2/workspaces/ws-z/runs":
		data = `{"type":"runs","id":"run-1","attributes":{"status":"applied"}}`
	case "/api/v2/state-versions", "/api/v2/state-versions/sv-0", "/api/v2/state-versions/sv-1", "/api/v2/state-versions/sv-a":
		versionFixture(w, r)
		return
	case "/api/v2/organizations":
		data = `{"id":"org-1","type":"organizations","attributes":{"name":"acme"}}`
	case "/api/v2/organizations/acme/projects":
		data = `{"id":"prj-1","type":"projects","attributes":{"name":"Default Project"}}`
	case "/api/v2/organizations/acme/workspaces":
		total = 2
		if r.URL.Query().Get("page[number]") == "1" {
			next = "2"
			data = `{"id":"ws-z","type":"workspaces","attributes":{"name":"z","tag-names":["dev","infra"],"locked":false,"terraform-version":"1.9.8","execution-mode":"remote","vcs-repo":{"identifier":"example/network"},"working-directory":"infra/dev","sensitive":"secret-value"},"relationships":{"current-state-version":{"data":{"id":"sv-1"}}}}`
		} else {
			current = 2
			stateRef := "null"
			if _, err := os.Stat("snapshot-a.meta"); err == nil {
				stateRef = `{"id":"sv-a"}`
			}
			data = fmt.Sprintf(`{"id":"ws-a","type":"workspaces","attributes":{"name":"a","vcs-repo":{"identifier":"https://private-secret@example.com"}},"relationships":{"current-state-version":{"data":%s}}}`, stateRef)
		}
	case "/api/v2/organizations/acme/stacks":
		data = `{"id":"st-dev","type":"stacks","attributes":{"name":"dev"}},{"id":"st-hidden","type":"stacks","attributes":{"name":"hidden"}}`
	case "/api/v2/stacks/st-dev/stack-deployments":
		data = `{"id":"std-api","type":"stack-deployments","attributes":{"name":"api"}}`
	case "/api/v2/stacks/st-dev/stack-states":
		data = `{"id":"sts-1","type":"stack-states","attributes":{"deployment":"api","is-current":true,"status":"completed","generation":1,"description":"private-description","url":"https://invalid/?signed-secret"}},{"id":"sts-old","type":"stack-states","attributes":{"deployment":"api","generation":1,"status":"completed","is-current":false}}`
	default:
		http.Error(w, "private-error", http.StatusForbidden)
		return
	}
	fmt.Fprintf(w, `{"data":[%s],"meta":{"pagination":{"current-page":%d,"next-page":%s,"total-pages":%d}}}`, data, current, next, total)
}

func TestAssessment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(fixture))
	defer server.Close()
	report := discover(t.Context(), server.URL, "synthetic-read-token", "acme")
	if report.Complete || report.Pages != 6 || len(report.Units) != 8 {
		t.Fatalf("%+v", report)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"private-", "secret", "synthetic-read-token"} {
		if strings.Contains(string(raw), bad) {
			t.Fatal("sensitive response leaked")
		}
	}
	for _, want := range []string{"Default Project", "example/network", "infra/dev", "1.9.8", "remote", "location-withheld", "ws-a", "ws-z", "sv-1", "std-api", "metadata-only", "stack-deployments-access-denied", "stack-states-access-denied"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestIncompletePaginationAndRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/organizations/acme/workspaces":
			fmt.Fprint(w, `{"data":[],"meta":{"pagination":{"current-page":1,"next-page":1}}}`)
		case "/api/v2/organizations/acme/stacks", "/api/v2/organizations/acme/projects":
			http.Redirect(w, r, "/forbidden", http.StatusFound)
		default:
			t.Error("followed redirect")
		}
	}))
	defer server.Close()
	report := discover(t.Context(), server.URL, "synthetic-read-token", "acme")
	if report.Complete || report.Pages != 1 || len(report.Gaps) != 6 {
		t.Fatal(report)
	}
}

func TestNoAccessIsNotAnEmptyOrganization(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(fixture))
	defer server.Close()
	report := discover(t.Context(), server.URL, "denied", "acme")
	if report.Complete || report.Pages != 0 || len(report.Units) != 0 {
		t.Fatal(report)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"workspaces", "stacks"} {
		if !strings.Contains(string(raw), kind+"-access-denied") {
			t.Fatal("missing permission gap", kind)
		}
	}
}

func TestIndependentPartialResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/organizations/acme/workspaces" && r.URL.Query().Get("page[number]") == "2" {
			fmt.Fprint(w, `{"data":null,"signed":"private-value"}`)
			return
		}
		fixture(w, r)
	}))
	defer server.Close()
	first := discover(t.Context(), server.URL, "synthetic-read-token", "acme")
	second := discover(t.Context(), server.URL, "synthetic-read-token", "acme")
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(again) || first.Complete || len(first.Units) != 7 {
		t.Fatal("unstable or incorrect partial results")
	}
	if !strings.Contains(string(raw), "workspaces-invalid-response") || strings.Contains(string(raw), "private-value") {
		t.Fatal("unexpected diagnostic")
	}
}

// Test binaries start in a private package directory. Persist simulated locks
// there so separate native invocations can exercise recovery.
func workspaceFixture(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") != "Bearer synthetic-read-token" {
		return false
	}
	switch r.URL.Path {
	case "/api/v2/workspaces/ws-z/actions/lock":
		if r.Method != "POST" {
			return false
		}
		var payload struct{ Reason string }
		if json.NewDecoder(r.Body).Decode(&payload) != nil || !validPath.MatchString(payload.Reason) {
			return false
		}
		f, err := os.OpenFile("source-lock", os.O_EXCL|os.O_WRONLY|os.O_CREATE, 0o600)
		if err != nil {
			http.Error(w, "conflict", http.StatusConflict)
			return true
		}
		_, _ = f.WriteString(payload.Reason)
		_ = f.Close()
		fmt.Fprint(w, `{"data":{"id":"ws-z","attributes":{"locked":true,"locked-reason":null}}}`)
		return true
	case "/api/v2/workspaces/ws-z":
		if r.Method != "GET" {
			return false
		}
	default:
		return false
	}
	reason, err := os.ReadFile("source-lock")
	fmt.Fprintf(w, `{"data":{"id":"ws-z","attributes":{"locked":%t,"locked-reason":%q},"relationships":{"locked-by":{"data":{"id":"operator"}},"current-state-version":{"data":{"id":"sv-1"}}}}}`, err == nil, string(reason))
	return true
}

func versionFixture(w http.ResponseWriter, r *http.Request) {
	list := r.URL.Path == "/api/v2/state-versions"
	if list && (r.URL.Query().Get("filter[workspace][name]") != "z" || r.URL.Query().Get("filter[organization][name]") != "acme") {
		http.Error(w, "wrong scope", http.StatusBadRequest)
		return
	}
	id, name, current, next := "sv-1", "snapshot", 1, "2"
	if strings.HasSuffix(r.URL.Path, "sv-0") || r.URL.Query().Get("page[number]") == "2" {
		id, name, current, next = "sv-0", "older", 2, "null"
	}
	workspace := "ws-z"
	if strings.HasSuffix(r.URL.Path, "/sv-a") {
		id, name, workspace = "sv-a", "snapshot-a", "ws-a"
	}
	metadata, err := os.ReadFile(name + ".meta")
	if err != nil {
		http.Error(w, "no fixture", http.StatusNotFound)
		return
	}
	var attrs map[string]any
	if json.Unmarshal(metadata, &attrs) != nil {
		http.Error(w, "invalid fixture", http.StatusBadRequest)
		return
	}
	attrs["status"] = "finalized"
	attrs["hosted-state-download-url"] = "http://" + r.Host + "/api/state-versions/" + id + "/hosted_state"
	row, _ := json.Marshal(map[string]any{"id": id, "attributes": attrs, "relationships": map[string]any{"workspace": map[string]any{"data": map[string]string{"id": workspace, "type": "workspaces"}}}})
	if list {
		fmt.Fprintf(w, `{"data":[%s],"meta":{"pagination":{"current-page":%d,"next-page":%s,"total-pages":2}}}`, row, current, next)
		return
	}
	fmt.Fprintf(w, `{"data":%s}`, row)
}

func hostedStateFixture(w http.ResponseWriter, r *http.Request) bool {
	var file string
	switch r.URL.Path {
	case "/api/state-versions/sv-1/hosted_state":
		file = "snapshot"
	case "/api/state-versions/sv-0/hosted_state":
		file = "older"
	case "/api/state-versions/sv-a/hosted_state":
		file = "snapshot-a"
	default:
		return false
	}
	if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer synthetic-read-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
	http.Redirect(w, r, "http://"+r.Host+"/signed/"+file, http.StatusFound)
	return true
}
