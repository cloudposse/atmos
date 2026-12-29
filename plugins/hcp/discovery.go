package main

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
)

const (
	pageLimit      = 1000
	requestTimeout = 15 * time.Second
)

var (
	location  = regexp.MustCompile(`^[a-zA-Z0-9_.-]+(/[a-zA-Z0-9_.-]+)*$`)
	validPath = regexp.MustCompile(`^[a-zA-Z0-9_][-a-zA-Z0-9_.]{0,254}$`)
)

// Decode only identifiers. Ignore variables, URLs, state descriptions and error bodies.
type resource struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes struct {
		Priority   *bool    `json:"priority"`
		Global     *bool    `json:"global"`
		Tags       []string `json:"tag-names"`
		Locked     *bool    `json:"locked"`
		Name       string   `json:"name"`
		Deployment string   `json:"deployment"`
		Current    *bool    `json:"is-current"`
		Status     string   `json:"status"`
		Generation *int     `json:"generation"`
		Repository struct {
			Identifier string `json:"identifier"`
		} `json:"vcs-repo"`
		Directory string `json:"working-directory"`
		Version   string `json:"terraform-version"`
		Mode      string `json:"execution-mode"`
	} `json:"attributes"`
	Relationships struct {
		State *struct {
			Data json.RawMessage `json:"data"`
		} `json:"current-state-version"`
		CurrentRun reference `json:"current-run"`
		Run        reference `json:"latest-deployment-run"`
		Project    reference `json:"project"`
	} `json:"relationships"`
}
type reference struct {
	Data struct {
		ID string `json:"id"`
	} `json:"data"`
}
type page struct {
	Included []resource `json:"included"`
	Data     []resource `json:"data"`
	Meta     struct {
		Pagination struct {
			Current int  `json:"current-page"`
			Next    *int `json:"next-page"`
			Total   int  `json:"total-pages"`
		} `json:"pagination"`
	} `json:"meta"`
}
type assessment struct {
	runs map[string]string
	protocol.Report
	token  string
	client *http.Client
}

func discover(ctx context.Context, endpoint, token, org string) protocol.Report {
	a := assessment{
		Report: protocol.Report{Endpoint: endpoint, Units: []protocol.Unit{}},
		token:  token,
		client: &http.Client{
			Timeout:       requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	// A successful list can silently omit objects outside the token's visibility.
	a.gap(org, "visibility-unverified")
	a.gap(org, "variable-precedence-unverified")
	a.gap(org, "external-readers-unverified")
	if org == "_organizations" {
		a.collect(ctx, "/organizations", "organizations", "account")
		return a.Report
	}
	prefix := "/organizations/" + org + "/"
	a.collect(ctx, prefix+"projects", "projects", org)
	a.collect(ctx, prefix+"workspaces", "workspaces", org)
	stacks := a.collect(ctx, prefix+"stacks", "stacks", org)
	for n := range stacks {
		stack := &stacks[n]
		base := "/stacks/" + stack.ID + "/"
		a.collect(ctx, base+"stack-deployments", "stack-deployments", stack.ID)
		a.collect(ctx, base+"stack-states", "stack-states", stack.ID)
	}
	return a.Report
}

func (a *assessment) gap(scope, code string) {
	a.Gaps = append(a.Gaps, protocol.Gap{Scope: scope, Code: code})
}

func (a *assessment) collect(ctx context.Context, path, kind, parent string) []protocol.Unit {
	start := len(a.Units)
	for n := 1; ; n++ {
		p, code := a.read(ctx, path, n)
		if code != "" {
			a.gap(parent, kind+"-"+code)
			break
		}
		a.Pages++
		a.runs = runStatuses(p.Included)
		a.appendUnits(p.Data, kind, parent)
		pg := p.Meta.Pagination
		if pg.Current != n || pg.Next == nil && pg.Total > n || pg.Next != nil && *pg.Next != n+1 {
			a.gap(parent, kind+"-pagination-unknown")
			break
		}
		if pg.Next == nil {
			break
		}
	}
	return a.Units[start:]
}

func (a *assessment) read(ctx context.Context, path string, n int) (page, string) {
	if n > pageLimit || ctx.Err() != nil {
		return page{}, "interrupted"
	}
	// Rebuild the next URL from the original scope, never from server-provided links.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Endpoint+"/api/v2"+path+"?page%5Bnumber%5D="+strconv.Itoa(n)+includeRuns(path), nil)
	if err != nil {
		return page{}, "invalid-request"
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/vnd.api+json")
	resp, err := a.client.Do(req)
	if err != nil {
		return page{}, "unavailable"
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return page{}, "disabled-or-hidden"
	case http.StatusTooManyRequests:
		return page{}, "rate-limited"
	case http.StatusUnauthorized, http.StatusForbidden:
		return page{}, "access-denied"
	default:
		return page{}, "unavailable"
	}
	return decodePage(resp.Body)
}

func decodePage(body io.Reader) (page, string) {
	data, err := io.ReadAll(io.LimitReader(body, protocol.MaxSize+1))
	var p page
	if err != nil || len(data) > protocol.MaxSize || json.Unmarshal(data, &p) != nil || p.Data == nil {
		return page{}, "invalid-response"
	}
	return p, ""
}

func (a *assessment) unit(r *resource, kind, parent string) protocol.Unit {
	u := protocol.Unit{ID: r.ID, Name: r.Attributes.Name, Kind: kind, Parent: parent}
	switch kind {
	case "workspaces", "stacks":
		u.Configuration = a.configuration(r)
		if id := r.Relationships.Project.Data.ID; id != "" {
			u.Parent = id
		}
		if kind == "workspaces" {
			a.workspaceMetadata(r, &u)
		}
	case "stack-deployments":
		u.Revision = r.Relationships.Run.Data.ID
		a.gap(u.ID, "hcl-revision-unverified")
	case "stack-states":
		u.Name = r.Attributes.Deployment
		u.Current = r.Attributes.Current
		u.Status = r.Attributes.Status
		if u.Current == nil || u.Status == "" {
			a.gap(u.ID, "current-status-unknown")
		}
		if g := r.Attributes.Generation; g != nil {
			u.Revision = strconv.Itoa(*g)
		}
		a.gap(u.ID, "metadata-only")
	}
	return u
}

func validUnitDisplayName(u *protocol.Unit) bool {
	if u.Kind == "projects" {
		return protocol.ValidProjectDisplayName(u.Name)
	}
	return validPath.MatchString(u.Name)
}

func (a *assessment) appendUnits(data []resource, kind, parent string) {
	for index := range data {
		r := &data[index]
		if r.Type != kind || !validPath.MatchString(r.ID) {
			a.gap(parent, kind+"-invalid-record")
			continue
		}
		u := a.unit(r, kind, parent)
		if u.Status != "" && !validPath.MatchString(u.Status) {
			a.gap(u.ID, "invalid-status")
			continue
		}
		if !validUnitDisplayName(&u) || !validPath.MatchString(u.Parent) || u.Revision != "" && !validPath.MatchString(u.Revision) {
			a.gap(u.ID, "invalid-metadata")
			continue
		}
		a.Units = append(a.Units, u)
	}
}

func (a *assessment) configuration(r *resource) *protocol.Configuration {
	c := protocol.Configuration{Repository: r.Attributes.Repository.Identifier, Directory: r.Attributes.Directory, EngineVersion: r.Attributes.Version, ExecutionMode: r.Attributes.Mode}
	for _, field := range []*string{&c.Repository, &c.Directory} {
		if *field != "" && (!fs.ValidPath(*field) || !location.MatchString(*field)) {
			*field = ""
			a.gap(r.ID, "location-withheld")
		}
	}
	for _, field := range []*string{&c.EngineVersion, &c.ExecutionMode} {
		if *field != "" && !validPath.MatchString(*field) {
			*field = ""
			a.gap(r.ID, "runtime-withheld")
		}
	}
	if c == (protocol.Configuration{}) {
		return nil
	}
	return &c
}

func includeRuns(path string) string {
	if strings.HasSuffix(path, "/workspaces") {
		return "&include=current-run"
	}
	return ""
}

func runStatuses(items []resource) map[string]string {
	out := map[string]string{}
	for j := range items {
		r := &items[j]
		if r.Type == "runs" && validPath.MatchString(r.Attributes.Status) {
			out[r.ID] = r.Attributes.Status
		}
	}
	return out
}

func (a *assessment) workspaceMetadata(r *resource, u *protocol.Unit) {
	u.Locked = r.Attributes.Locked
	if id := r.Relationships.CurrentRun.Data.ID; validPath.MatchString(id) {
		u.RunID = id
		u.RunStatus = a.runs[id]
	}
	for _, tag := range r.Attributes.Tags {
		if validPath.MatchString(tag) {
			u.Tags = append(u.Tags, tag)
		} else {
			a.gap(r.ID, "tag-withheld")
		}
	}
	slices.Sort(u.Tags)
	state := r.Relationships.State
	if state != nil && string(state.Data) == "null" {
		u.NoState = true
		return
	}
	var v struct {
		ID string `json:"id"`
	}
	if state == nil || json.Unmarshal(state.Data, &v) != nil || v.ID == "" {
		a.gap(u.ID, "state-version-unknown")
		return
	}
	u.Revision = v.ID
}
