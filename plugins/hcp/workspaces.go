package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

var errRate = errors.New("source rate limited")

const (
	checkAction = "check"
	lockAction  = "lock"
)

type versionRecord struct {
	Relationships struct {
		Workspace reference `json:"workspace"`
	} `json:"relationships"`
	ID         string `json:"id"`
	Attributes struct {
		MD5          string `json:"md5"`
		SHA256       string `json:"sha256"`
		Serial       *int64 `json:"serial"`
		Status       string `json:"status"`
		Lineage      string `json:"lineage"`
		Version      string `json:"terraform-version"`
		Format       int    `json:"state-version"`
		Snapshot     string `json:"hosted-state-download-url"`
		Intermediate bool   `json:"intermediate"`
	} `json:"attributes"`
}

func (v *versionRecord) metadata() (adoption.StateVersion, error) {
	a := &v.Attributes
	if !validPath.MatchString(v.ID) || a.Serial == nil || *a.Serial < 0 || a.Status != "finalized" || a.Intermediate {
		return adoption.StateVersion{}, errScope
	}
	if a.Lineage != "" && !validPath.MatchString(a.Lineage) || a.Version != "" && !validPath.MatchString(a.Version) {
		return adoption.StateVersion{}, errScope
	}
	return adoption.StateVersion{ID: v.ID, Serial: *a.Serial, Lineage: a.Lineage, EngineVersion: a.Version, Format: a.Format}, nil
}

type pagination struct {
	Current int  `json:"current-page"`
	Next    *int `json:"next-page"`
	Total   int  `json:"total-pages"`
}

func (r *reader) pages(ctx context.Context, path string, params url.Values, visit func(json.RawMessage) error) error {
	for n := 1; n <= pageLimit; n++ {
		params.Set("page[number]", strconv.Itoa(n))
		raw, err := r.get(ctx, r.endpoint+"/api/v2/"+path+"?"+params.Encode(), true)
		if err != nil {
			return err
		}
		var page struct {
			Data []json.RawMessage `json:"data"`
			Meta struct {
				Pagination pagination `json:"pagination"`
			} `json:"meta"`
		}
		if json.Unmarshal(raw, &page) != nil || page.Data == nil {
			return errScope
		}
		for _, row := range page.Data {
			if err = visit(row); err != nil {
				return err
			}
		}
		pg := page.Meta.Pagination
		if pg.Current != n {
			return errScope
		}
		if pg.done(n) {
			return nil
		}
		if !pg.validNext(n) {
			return errScope
		}
	}
	return errScope
}

func (r *reader) history(ctx context.Context, q *adoption.Request) (map[string]adoption.StateVersion, error) {
	params := url.Values{"filter[workspace][name]": {q.Selection.Name}, "filter[organization][name]": {q.Organization}, "filter[status]": {"finalized"}}
	versions := map[string]adoption.StateVersion{}
	err := r.pages(ctx, "state-versions", params, func(raw json.RawMessage) error {
		var row versionRecord
		if json.Unmarshal(raw, &row) != nil {
			return errScope
		}
		m, err := row.metadata()
		if err != nil || versions[m.ID].ID != "" {
			return errScope
		}
		versions[m.ID] = m
		return nil
	})
	if err != nil {
		return nil, err
	}
	if versions[q.Selection.Revision].ID == "" {
		return nil, errScope
	}
	return versions, nil
}

func (r *reader) workspace(ctx context.Context, q *adoption.Request, result *adoption.Evidence) error {
	id := q.Selection.Revision
	if q.Archive != "" {
		if !validPath.MatchString(q.Archive) || q.Archive == id || !validPath.MatchString(q.Selection.ID) {
			return errScope
		}
		return r.snapshot(ctx, q.Archive, nil, result, q)
	}
	if !q.History {
		return r.snapshot(ctx, id, nil, result, q)
	}
	versions, err := r.history(ctx, q)
	if err != nil {
		return err
	}
	if versions[id].ID == "" {
		return errScope
	}
	for _, version := range versions {
		if version.ID != id {
			result.History = append(result.History, version)
		}
	}
	return r.snapshot(ctx, id, versions, result, q)
}

func (r *reader) snapshot(ctx context.Context, id string, versions map[string]adoption.StateVersion, result *adoption.Evidence, q *adoption.Request) error {
	row, err := r.version(ctx, id)
	if err != nil {
		return err
	}
	if q.Archive != "" && row.Relationships.Workspace.Data.ID != q.Selection.ID {
		return errScope
	}
	meta, err := row.metadata()
	if err != nil || versions != nil && versions[id] != meta {
		return errScope
	}
	// HCP can return an authenticated API URL that redirects to signed
	// storage. Only the exact source endpoint for this revision gets the token.
	snapshotURL := row.Attributes.Snapshot
	authorized := snapshotURL == r.endpoint+"/api/state-versions/"+id+"/hosted_state"
	snapshot, err := r.get(ctx, snapshotURL, authorized)
	if err != nil {
		return err
	}
	after, err := r.version(ctx, id)
	if err != nil {
		return err
	}
	if q.Archive != "" && after.Relationships.Workspace.Data.ID != q.Selection.ID {
		return errScope
	}
	return row.validateDownload(after, &meta, snapshot, result, q.IncludeSnapshot)
}

func (row *versionRecord) validateDownload(after *versionRecord, meta *adoption.StateVersion, snapshot []byte, result *adoption.Evidence, include bool) error {
	current, err := after.metadata()
	if err != nil || current != *meta {
		return errScope
	}
	if row.Attributes.MD5 != after.Attributes.MD5 || row.Attributes.SHA256 != after.Attributes.SHA256 {
		return errPayload
	}
	result.Identity, err = row.verifyPayload(snapshot)
	if err != nil {
		return err
	}
	result.State = meta
	result.Digest = fmt.Sprintf("%x", sha256.Sum256(snapshot))
	if include {
		result.Snapshot = snapshot
	}
	return nil
}

func (r *reader) version(ctx context.Context, id string) (*versionRecord, error) {
	raw, err := r.get(ctx, r.endpoint+"/api/v2/state-versions/"+id, true)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Data versionRecord `json:"data"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Data.ID != id {
		return nil, errScope
	}
	return &doc.Data, nil
}

type workspaceLock struct {
	ID         string `json:"id"`
	Attributes struct {
		Locked *bool  `json:"locked"`
		Reason string `json:"locked-reason"`
	} `json:"attributes"`
	Relationships struct {
		Owner reference `json:"locked-by"`
		State reference `json:"current-state-version"`
	} `json:"relationships"`
}

func (r *reader) exclusive(ctx context.Context, q *adoption.Request) (string, error) {
	if q.Selection.Kind != workspaceKind || !validPath.MatchString(q.Selection.ID) || !validPath.MatchString(q.Reason) {
		return "", errScope
	}
	path := "workspaces/" + q.Selection.ID
	if err := r.pages(ctx, path+"/runs", url.Values{}, terminalRun); err != nil {
		return "", err
	}
	raw, err := r.get(ctx, r.endpoint+"/api/v2/"+path, true)
	if err != nil {
		return "", err
	}
	var doc struct {
		Data workspaceLock `json:"data"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return "", errScope
	}
	w := &doc.Data
	return r.resolveLock(ctx, path, w, q)
}

func (r *reader) resolveLock(ctx context.Context, path string, w *workspaceLock, q *adoption.Request) (string, error) {
	if w.ID != q.Selection.ID || w.Attributes.Locked == nil || w.Relationships.State.Data.ID != q.Selection.Revision {
		return "", errScope
	}
	if !*w.Attributes.Locked && q.Action == lockAction && q.Owner == "" {
		return r.acquire(ctx, path, q)
	}
	return w.owned(q)
}

func (w *workspaceLock) owned(q *adoption.Request) (string, error) {
	owner := w.Relationships.Owner.Data.ID
	if !*w.Attributes.Locked || w.Attributes.Reason != q.Reason || !validPath.MatchString(owner) || q.Owner != "" && owner != q.Owner {
		return "", errScope
	}
	return owner, nil
}

func terminalRun(raw json.RawMessage) error {
	var run resource
	if json.Unmarshal(raw, &run) != nil || run.Type != "runs" {
		return errScope
	}
	switch run.Attributes.Status {
	case "applied", "canceled", "discarded", "errored", "planned_and_finished", "policy_soft_failed", "force_canceled":
		return nil
	default:
		return errScope
	}
}

// A successful lock is deliberately retained for manual handoff or recovery.
// This client has no unlock, force-unlock or run-write operation.
func (r *reader) acquire(ctx context.Context, path string, q *adoption.Request) (string, error) {
	body, _ := json.Marshal(map[string]string{"reason": q.Reason})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint+"/api/v2/"+path+"/actions/lock", bytes.NewReader(body))
	if err != nil {
		return "", errScope
	}
	req.Header.Set("Content-Type", "application/vnd.api+json")
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.client.Do(req)
	if err != nil {
		return "", errScope
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errScope
	}
	// The POST may omit ownership fields. Only a fresh read can confirm them.
	check := *q
	check.Action = checkAction
	return r.exclusive(ctx, &check)
}

func (pg pagination) done(n int) bool { return pg.Next == nil && pg.Total <= n }
func (pg pagination) validNext(n int) bool {
	return pg.Next != nil && *pg.Next == n+1 && (pg.Total == 0 || pg.Total >= *pg.Next)
}
