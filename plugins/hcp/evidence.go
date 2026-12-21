package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

const workspaceKind = "workspaces"

type reader struct {
	endpoint, token string
	client          *http.Client
}

// Never forward a bearer grant on a signed URL or follow arbitrary redirects.
func (r *reader) get(ctx context.Context, target string, authorized bool) ([]byte, error) {
	if !r.allowed(target, authorized) {
		return nil, errScope
	}
	return r.download(ctx, target, authorized)
}

func (r *reader) allowed(target string, authorized bool) bool {
	u, err := url.Parse(target)
	if err != nil || u.User != nil || u.Fragment != "" {
		return false
	}
	origin := u.Scheme + "://" + u.Host
	if origin != r.endpoint && (authorized || origin != "https://archivist.terraform.io" || r.endpoint != "https://app.terraform.io") {
		return false
	}
	return true
}

func (r *reader) download(ctx context.Context, target string, authorized bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, errScope
	}
	if authorized {
		req.Header.Set("Authorization", "Bearer "+r.token)
		req.Header.Set("Content-Type", "application/vnd.api+json")
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, errScope
	}
	defer resp.Body.Close()
	if authorized && resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest {
		return r.get(ctx, resp.Header.Get("Location"), false)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, errRate
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errScope
	}
	return readEvidence(resp.Body)
}

var errTooLarge = errors.New("source payload too large")

func readEvidence(body io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(body, protocol.MaxSize+1))
	if len(b) > protocol.MaxSize {
		return nil, errTooLarge
	}
	if err != nil || len(b) == 0 {
		return nil, errScope
	}
	return b, nil
}

func affects(g protocol.Gap, s *adoption.Selection) bool {
	if s.Kind == workspaceKind {
		return strings.HasPrefix(g.Code, "workspaces-")
	}
	return strings.HasPrefix(g.Code, "stacks-") || g.Scope == s.Parent && (strings.HasPrefix(g.Code, "stack-states-") || strings.HasPrefix(g.Code, "stack-deployments-"))
}

func sameDeployment(s *adoption.Selection, u *protocol.Unit) bool {
	return s.Kind == "stack-deployments" && u.Kind == "stack-states" && u.Parent == s.Parent && u.Name == s.Name
}

func matchesUnit(u *protocol.Unit, s *adoption.Selection) bool {
	return u.Name == s.Name && u.Parent == s.Parent && (u.Kind != workspaceKind || u.Revision == s.Revision)
}

func matches(report *protocol.Report, s *adoption.Selection) bool {
	found := 0
	for _, g := range report.Gaps {
		if affects(g, s) {
			return false
		}
	}
	for n := range report.Units {
		u := &report.Units[n]
		if u.Kind == s.Kind && u.ID == s.ID {
			if !matchesUnit(u, s) {
				return false
			}
			found++
		}
	}
	return found == 1 && (s.Kind == workspaceKind || matchesState(report, s))
}

func matchesState(report *protocol.Report, s *adoption.Selection) bool {
	current := 0
	for n := range report.Units {
		u := &report.Units[n]
		if !sameDeployment(s, u) {
			continue
		}
		if u.Current == nil {
			return false
		}
		if *u.Current {
			if u.Status != "completed" || u.ID != s.Revision {
				return false
			}
			current++
		}
	}
	return current == 1
}

func evidence(endpoint string) func(context.Context, string, string, json.RawMessage) (any, error) {
	return func(ctx context.Context, org, token string, raw json.RawMessage) (any, error) {
		var request adoption.Request
		if json.Unmarshal(raw, &request) != nil || request.Organization != org || !validPath.MatchString(org) || token == "" {
			return nil, errScope
		}
		return readSelected(ctx, endpoint, org, token, &request)
	}
}

func readSelected(ctx context.Context, endpoint, org, token string, request *adoption.Request) (any, error) {
	s := request.Selection
	if !validPath.MatchString(s.Revision) && !(request.Action == adoption.WorkspaceAccessAction && s.Revision == "") {
		return nil, errScope
	}
	report := discover(ctx, endpoint, token, org)
	if !matches(&report, &s) {
		return nil, errScope
	}
	r := reader{endpoint: endpoint, token: token, client: &http.Client{Timeout: requestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if request.Action == adoption.WorkspaceAccessAction {
		return r.workspaceAccess(ctx, request)
	}
	result, err := r.fetch(ctx, request)
	if errors.Is(err, errTooLarge) {
		return &adoption.Evidence{Revision: s.Revision, Problem: "payload-too-large"}, nil
	}
	if errors.Is(err, errPayload) {
		return &adoption.Evidence{Revision: s.Revision, Problem: "payload-mismatch"}, nil
	}
	if errors.Is(err, errRate) {
		return &adoption.Evidence{Revision: s.Revision, Problem: "rate-limited"}, nil
	}
	if err != nil && request.Action != "" {
		return &adoption.Evidence{Revision: s.Revision, Problem: "exclusivity-unconfirmed"}, nil
	}
	if err != nil {
		return nil, errScope
	}
	report = discover(ctx, endpoint, token, org)
	if !matches(&report, &s) {
		return nil, errScope
	}
	return result, nil
}

func (r *reader) fetch(ctx context.Context, q *adoption.Request) (*adoption.Evidence, error) {
	s := q.Selection
	result := &adoption.Evidence{Revision: s.Revision}
	if q.Action != "" {
		if q.Action != lockAction && q.Action != checkAction {
			return nil, errScope
		}
		owner, err := r.exclusive(ctx, q)
		result.Owner = owner
		return result, err
	}
	if s.Kind == workspaceKind {
		if err := r.workspace(ctx, q, result); err != nil {
			return nil, err
		}
		return result, nil
	}
	if s.Kind != "stack-deployments" {
		return nil, errScope
	}
	data, err := r.get(ctx, r.endpoint+"/api/v2/stack-states/"+s.Revision+"/description", true)
	if err != nil {
		return nil, err
	}
	result.Objects, err = objects(data)
	if err != nil {
		return nil, errScope
	}
	result.Digest = fmt.Sprintf("%x", sha256.Sum256(data))
	return result, nil
}
