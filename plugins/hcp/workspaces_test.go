package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

func workspaceRequest() adoption.Request {
	return adoption.Request{Organization: "acme", Selection: adoption.Selection{Kind: workspaceKind, Parent: "acme", ID: "ws-z", Name: "z", Revision: "sv-1"}}
}

func TestWorkspaceHistoryAndOwnership(t *testing.T) {
	t.Chdir(t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(fixture))
	defer server.Close()
	read := func(q adoption.Request) *adoption.Evidence {
		t.Helper()
		raw, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		value, err := evidence(server.URL)(t.Context(), "acme", "synthetic-read-token", raw)
		if err != nil {
			t.Fatal(err)
		}
		return value.(*adoption.Evidence)
	}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(name, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	q := workspaceRequest()
	q.History = true
	q.IncludeSnapshot = true
	for serial, name := range []string{"older", "snapshot"} {
		data := []byte(fmt.Sprintf(`{"serial":%d,"lineage":"abc"}`, serial))
		write(name+".meta", data)
		write(name, data)
	}
	current := read(q)
	if len(current.History) != 1 || current.History[0].ID != "sv-0" || current.Identity != "serial-and-lineage" {
		t.Fatal("missing historical state or identity")
	}
	q.Archive = "sv-0"
	old := read(q)
	if old.State.ID != "sv-0" || old.Digest == current.Digest {
		t.Fatal("archive resolved to active version")
	}
	write("snapshot", old.Snapshot)
	write("older", current.Snapshot)
	for _, id := range []string{"", "sv-0"} {
		q.Archive = id
		if result := read(q); result.Problem == "" || len(result.Snapshot) != 0 {
			t.Fatal("swapped payload accepted")
		}
	}
	q = workspaceRequest()
	q.Action = lockAction
	q.Reason = "review-123"
	owner := read(q).Owner
	if owner != "operator" {
		t.Fatal("lock was not confirmed")
	}
	q.Action = checkAction
	q.Owner = owner
	if read(q).Owner != owner {
		t.Fatal("lost owned lock")
	}
	q.Owner = "another"
	if read(q).Problem != "exclusivity-unconfirmed" {
		t.Fatal("accepted foreign lock")
	}
	data, err := os.ReadFile("source-lock")
	if err != nil || !bytes.Equal(data, []byte(q.Reason)) {
		t.Fatal("source lock changed")
	}
}

func TestInvalidWorkspaceResponses(t *testing.T) {
	q := workspaceRequest()
	q.History = true
	const row = `{"id":"sv-1","attributes":{"serial":1,"status":"finalized"}}`
	const meta = `,"meta":{"pagination":{"current-page":1,"total-pages":1}}}`
	for _, body := range []string{`{"data":[` + row + `]` + meta, "invalid", `{"data":[]}`, `{"data":[false]}`, `{"data":[{}]}`, `{"data":[` + row + "," + row + `]` + meta, `{"data":[` + row + `],"meta":{"pagination":{"current-page":1,"total-pages":2}}}`, `{"data":[],"meta":{"pagination":{"current-page":1}}}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		r := reader{endpoint: server.URL, client: server.Client()}
		_, err := r.history(t.Context(), &q)
		server.Close()
		if body == `{"data":[`+row+`]`+meta {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err == nil {
			t.Fatalf("accepted invalid history %s", body)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }))
	defer server.Close()
	r := reader{endpoint: server.URL, client: server.Client()}
	for _, action := range []string{"", "check", "unlock"} {
		q.Action = action
		q.Reason = "attempt"
		if _, err := r.fetch(t.Context(), &q); err == nil {
			t.Fatal("accepted unavailable evidence")
		}
	}
	q.Action = ""
	q.History = false
	if _, err := r.fetch(t.Context(), &q); err == nil {
		t.Fatal("accepted unavailable snapshot")
	}
	if _, err := r.acquire(t.Context(), "workspaces/ws-z", &q); err == nil {
		t.Fatal("accepted unavailable lock")
	}
	if _, err := r.exclusive(t.Context(), &adoption.Request{}); err == nil {
		t.Fatal("unscoped lock")
	}
}

func TestVersionEvidenceChanges(t *testing.T) {
	var row versionRecord
	if err := json.Unmarshal([]byte(`{"id":"sv-1","attributes":{"serial":1,"status":"finalized"}}`), &row); err != nil {
		t.Fatal(err)
	}
	meta, err := row.metadata()
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{"serial":-1}`, `{"lineage":"..//"}`, `{"lineage":null}`, `{"serial":1,"serial":1}`} {
		if _, err = row.verifyPayload([]byte(raw)); err == nil {
			t.Fatal("accepted malformed identity")
		}
	}
	for _, opaque := range []string{"raw", "[]"} {
		if status, err := row.verifyPayload([]byte(opaque)); err != nil || status != "unverifiable" {
			t.Fatal("opaque state falsely verified")
		}
	}
	after := row
	after.Attributes.MD5 = "changed"
	if !errors.Is(row.validateDownload(&after, &meta, nil, &adoption.Evidence{}, false), errPayload) {
		t.Fatal("accepted changed checksum")
	}
	after.Attributes.Lineage = "../invalid"
	if !errors.Is(row.validateDownload(&after, &meta, nil, &adoption.Evidence{}, false), errScope) {
		t.Fatal("accepted malformed metadata")
	}
	after = row
	if _, err = after.metadata(); err != nil {
		t.Fatal(err)
	}
	after.Attributes.Intermediate = true
	if _, err = after.metadata(); err == nil {
		t.Fatal("accepted intermediate version")
	}
}

func TestSourceContract(t *testing.T) {
	d := description()
	if d.PluginName == "" || len(d.Exports) != 1 || d.Exports[0].Kind != "hcp" || sourceEndpoint(t.Context(), "") != "" {
		t.Fatal("invalid source contract")
	}
	server := httptest.NewServer(http.HandlerFunc(fixture))
	defer server.Close()
	endpoint := sourceEndpoint(t.Context(), server.URL)
	catalog := discover(t.Context(), endpoint, "synthetic-read-token", "_organizations")
	if len(catalog.Units) == 0 {
		t.Fatal("missing organizations")
	}
	read := evidence(endpoint)
	for _, raw := range []string{`{}`, `{"organization":"acme"}`, `{"organization":"acme","selection":{"revision":"wrong","kind":"workspaces","id":"ws-z"}}`} {
		if _, err := read(t.Context(), "acme", "synthetic-read-token", []byte(raw)); err == nil {
			t.Fatal("accepted invalid request")
		}
	}
}

func TestRunAndMetadataGaps(t *testing.T) {
	var rows []resource
	err := json.Unmarshal([]byte(`[{"type":"runs","id":"run-a","attributes":{"status":"pending"}},{"type":"workspaces","id":"ws-z","attributes":{"name":"z","tag-names":["bad/tag"]},"relationships":{"project":{"data":{"id":"pr-a"}},"current-run":{"data":{"id":"run-a"}}}},{"type":"workspaces","id":"ws-b","attributes":{"name":"bad/name"}}]`), &rows)
	if err != nil {
		t.Fatal(err)
	}
	a := assessment{runs: runStatuses(rows)}
	a.appendUnits(rows, workspaceKind, "acme")
	if len(a.Units) != 1 || a.Units[0].Parent != "pr-a" || a.Units[0].RunStatus != "pending" || len(a.Gaps) < 4 {
		t.Fatalf("missing metadata or gaps: %+v", a.Report)
	}
	if _, code := a.read(t.Context(), "", pageLimit+1); code != "interrupted" {
		t.Fatal(code)
	}
	if terminalRun([]byte("{}")) == nil {
		t.Fatal("accepted missing run status")
	}
}

func TestFailedSourceReads(t *testing.T) {
	for status, want := range map[int]string{429: "rate-limited", 500: "unavailable"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		a := assessment{client: srv.Client()}
		a.Endpoint = srv.URL
		if _, got := a.read(t.Context(), "/workspaces", 1); got != want {
			t.Fatal(got)
		}
		srv.Close()
		if _, got := a.read(t.Context(), "/workspaces", 1); got != "unavailable" {
			t.Fatal(got)
		}
	}
	if _, err := readEvidence(bytes.NewReader(nil)); err == nil {
		t.Fatal("accepted empty evidence")
	}
	r := reader{endpoint: ":bad"}
	if _, err := r.download(t.Context(), r.endpoint, false); err == nil {
		t.Fatal("accepted invalid URL")
	}
	if _, err := r.acquire(t.Context(), "workspaces/ws-z", &adoption.Request{}); err == nil {
		t.Fatal("accepted invalid lock URL")
	}
	if _, err := r.fetch(t.Context(), &adoption.Request{}); err == nil {
		t.Fatal("accepted unknown kind")
	}
}

func TestRunTerminalStates(t *testing.T) {
	for _, status := range []string{"planned_and_finished", "policy_soft_failed", "policy_override", "unknown"} {
		raw := fmt.Sprintf(`{"type":"runs","attributes":{"status":%q}}`, status)
		if (terminalRun([]byte(raw)) == nil) != (status == "planned_and_finished" || status == "policy_soft_failed") {
			t.Fatal(status)
		}
	}
}

func TestDirectArchiveRead(t *testing.T) {
	q := workspaceRequest()
	q.Archive = "sv-old"
	q.History = true
	for _, foreignAt := range []int32{0, 1, 2} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v2/state-versions/sv-old":
				id := "ws-z"
				if calls.Add(1) == foreignAt {
					id = "ws-other"
				}
				fmt.Fprintf(w, `{"data":{"id":"sv-old","relationships":{"workspace":{"data":{"id":%q}}},"attributes":{"serial":1,"lineage":"abc","status":"finalized","hosted-state-download-url":"http://%s/signed"}}}`, id, r.Host)
			case "/signed":
				fmt.Fprint(w, `{"serial":1,"lineage":"abc"}`)
			default:
				t.Errorf("unexpected history request %s", r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		r := reader{endpoint: srv.URL, client: srv.Client()}
		_, err := r.fetch(t.Context(), &q)
		srv.Close()
		if (err == nil) != (foreignAt == 0) || foreignAt == 0 && calls.Load() != 2 {
			t.Fatalf("foreign read %d: %v", foreignAt, err)
		}
	}
}

func TestHostedStateAuthenticatesBeforeSignedRedirect(t *testing.T) {
	const payload = `{"serial":1,"lineage":"abc"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/state-versions/sv-1":
			fmt.Fprintf(w, `{"data":{"id":"sv-1","attributes":{"serial":1,"lineage":"abc","status":"finalized","hosted-state-download-url":"http://%s/api/state-versions/sv-1/hosted_state"}}}`, r.Host)
		case "/api/state-versions/sv-1/hosted_state":
			if r.Header.Get("Authorization") != "Bearer synthetic-token" {
				t.Error("source token missing")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "http://"+r.Host+"/signed", http.StatusFound)
		case "/signed":
			if r.Header.Get("Authorization") != "" {
				t.Error("source token reached signed download")
			}
			fmt.Fprint(w, payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r := reader{endpoint: server.URL, token: "synthetic-token", client: client}
	q := workspaceRequest()
	q.IncludeSnapshot = true
	var got adoption.Evidence
	if err := r.workspace(t.Context(), &q, &got); err != nil {
		t.Fatal(err)
	}
	if string(got.Snapshot) != payload {
		t.Fatal("snapshot bytes changed")
	}
}
