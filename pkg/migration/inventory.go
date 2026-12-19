// Package migration defines the secret-free assessment exchanged with discovery plugins.
package migration

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"regexp"
	"slices"

	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/pkg/perf"
)

var (
	ErrInvalid = errors.New("invalid migration inventory")
	location   = regexp.MustCompile(`^[a-zA-Z0-9_.-]+(/[a-zA-Z0-9_.-]+)*$`)
	identifier = regexp.MustCompile(`^[a-zA-Z0-9_][-a-zA-Z0-9_.:]{0,255}$`)
)

type Source struct {
	Adapter string `json:"adapter,omitempty"`
	Name    string `json:"name"`
	Package string `json:"package"`
	Version string `json:"version"`
}

type Inventory struct {
	Schema       int    `json:"schema"`
	Source       Source `json:"source"`
	Organization string `json:"organization"`
	protocol.Report
}

func ValidID(s string) bool {
	defer perf.Track(nil, "migration.ValidID")()
	return identifier.MatchString(s)
}

// Decode rejects unexpected fields instead of persisting arbitrary plugin output.
func Decode(raw []byte, target any) error {
	defer perf.Track(nil, "migration.Decode")()
	return decode(raw, target, protocol.MaxSize)
}

// DecodeEvidence applies the same strict JSON rules to the larger evidence stream.
func DecodeEvidence(raw []byte, target any) error {
	defer perf.Track(nil, "migration.DecodeEvidence")()
	return decode(raw, target, protocol.MaxEvidenceSize)
}

func decode(raw []byte, target any, limit int) error {
	if len(raw) > limit || !json.Valid(raw) {
		return ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(target) != nil {
		return ErrInvalid
	}
	return nil
}

func (i *Inventory) Normalize() error {
	defer perf.Track(nil, "migration.Inventory.Normalize")()
	if !i.validHeader() {
		return ErrInvalid
	}
	if err := i.normalizeUnits(); err != nil {
		return err
	}
	for _, g := range i.Gaps {
		if !ValidID(g.Scope) || !ValidID(g.Code) {
			return ErrInvalid
		}
	}
	slices.SortFunc(i.Gaps, func(a, b protocol.Gap) int { return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Code, b.Code)) })
	return nil
}

func (s *Source) valid() bool {
	return (s.Adapter == "" || ValidID(s.Adapter)) && ValidID(s.Name) && s.Version != "" && s.Package != ""
}

func (i *Inventory) validHeader() bool {
	return i.Source.valid() && i.Schema == protocol.Version &&
		ValidID(i.Organization) && validEndpoint(i.Endpoint) && i.Pages >= 0 && i.Units != nil && i.Complete == (len(i.Gaps) == 0)
}

func (i *Inventory) normalizeUnits() error {
	slices.SortFunc(i.Units, func(a, b protocol.Unit) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID)) })
	for n := range i.Units {
		u := &i.Units[n]
		if !validUnit(u) {
			return ErrInvalid
		}
		if n > 0 && i.Units[n-1].Kind == u.Kind && i.Units[n-1].ID == u.ID {
			return ErrInvalid
		}
	}
	return nil
}

func validUnitName(kind, name string) bool {
	if kind == "projects" {
		return protocol.ValidProjectDisplayName(name)
	}
	return ValidID(name)
}

func validUnit(u *protocol.Unit) bool {
	return validWorkspaceMetadata(u) && validConfiguration(u.Configuration) && ValidID(u.ID) && ValidID(u.Kind) && validUnitName(u.Kind, u.Name) &&
		(u.Parent == "" || ValidID(u.Parent)) && (u.Revision == "" || ValidID(u.Revision))
}

func validEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && u.Scheme != "" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Path == ""
}

func validConfiguration(c *protocol.Configuration) bool {
	if c == nil {
		return true
	}
	return validLocation(c.Repository) && validLocation(c.Directory) && (c.EngineVersion == "" || ValidID(c.EngineVersion)) && (c.ExecutionMode == "" || ValidID(c.ExecutionMode))
}

func validLocation(s string) bool {
	return s == "" || fs.ValidPath(s) && location.MatchString(s)
}

func validWorkspaceMetadata(u *protocol.Unit) bool {
	if u.Status != "" && !ValidID(u.Status) {
		return false
	}
	if u.NoState && u.Revision != "" {
		return false
	}
	for _, v := range u.Tags {
		if !ValidID(v) {
			return false
		}
	}
	return (u.RunID == "" || ValidID(u.RunID)) && (u.RunStatus == "" || ValidID(u.RunStatus))
}
