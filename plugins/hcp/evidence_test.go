package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudposse/atmos/pkg/migration/protocol"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

func TestRevisionRechecked(t *testing.T) {
	var changed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/signed/description" {
			changed.Store(true)
		}
		if changed.Load() && strings.HasSuffix(r.URL.Path, "/stack-states") {
			record := httptest.NewRecorder()
			fixture(record, r)
			_, _ = w.Write([]byte(strings.ReplaceAll(record.Body.String(), "sts-1", "sts-new")))
			return
		}
		fixture(w, r)
	}))
	defer server.Close()
	q := adoption.Request{Organization: "acme", Selection: adoption.Selection{Kind: "stack-deployments", ID: "std-api", Parent: "st-dev", Name: "api", Revision: "sts-1"}}
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	_, err = evidence(server.URL)(t.Context(), "acme", "synthetic-read-token", raw)
	if err == nil || !changed.Load() {
		t.Fatal("expected rejection after state ID changed within the same generation")
	}
}

func TestSignedEndpointEscape(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("request escaped origin") }))
	defer bad.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, bad.URL, http.StatusFound) }))
	defer source.Close()
	r := reader{endpoint: source.URL, token: "synthetic", client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if _, err := r.get(t.Context(), source.URL, true); err == nil {
		t.Fatal("accepted untrusted URL")
	}
}

func TestDescriptionOnlySuppliesAddresses(t *testing.T) {
	data := []byte(`{"format_version":"1","resource_instances":[{"component_instance_address":"component.any","address":"module.foo.other_type.x[0]","values":{"id":"never-use"}}]}`)
	got, err := objects(data)
	if err != nil || len(got) != 1 || got[0].Address != "module.foo.other_type.x[0]" {
		t.Fatal("missing address")
	}
	encoded, err := json.Marshal(got)
	if err != nil || strings.Contains(string(encoded), "never-use") {
		t.Fatal("value escaped description")
	}
	for _, bad := range []string{"{}", `{"format_version":"2"}`, `{"format_version":"1","resource_instances":[{}]}`} {
		if _, err = objects([]byte(bad)); err == nil {
			t.Fatal("accepted incomplete scope")
		}
	}
}

func TestStacksNotEnabled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/stacks") {
			http.NotFound(w, r)
			return
		}
		fixture(w, r)
	}))
	defer server.Close()
	r := discover(t.Context(), server.URL, "synthetic-read-token", "acme")
	data, err := json.Marshal(r)
	if err != nil || r.Complete || !strings.Contains(string(data), "stacks-disabled-or-hidden") || !strings.Contains(string(data), "ws-z") {
		t.Fatal("missing partial inventory or disabled Stacks gap")
	}
}

func TestOversizeEvidence(t *testing.T) {
	if _, err := readEvidence(strings.NewReader(strings.Repeat("x", protocol.MaxSize+1))); !errors.Is(err, errTooLarge) {
		t.Fatalf("expected source size error, got %v", err)
	}
}
