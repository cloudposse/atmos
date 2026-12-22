// Package protocol defines Terraform adoption requests and source evidence.
package protocol

// Selection identifies an exact source version. Parent and name bind a deployment
// to its Stack. Revision must be the state ID, never a generation number.
type Selection struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Parent   string `json:"parent"`
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

// Evidence is returned only for an explicit selection, never in discovery.
type StateVersion struct {
	ID            string `json:"id"`
	Serial        int64  `json:"serial"`
	Lineage       string `json:"lineage,omitempty"`
	EngineVersion string `json:"engine_version,omitempty"`
	Format        int    `json:"format,omitempty"`
}

const WorkspaceAccessAction = "workspace-access"

// WorkspaceAccess describes visible authorizations, not usage or historical inputs.
type WorkspaceAccess struct {
	Workspace              string        `json:"workspace"`
	Consumers              []string      `json:"authorized_consumers"`
	VariableSets           []VariableSet `json:"variable_sets"`
	ConsumersIncomplete    bool          `json:"consumers_incomplete"`
	VariableSetsIncomplete bool          `json:"variable_sets_incomplete"`
}

type VariableSet struct {
	ID       string `json:"id"`
	Priority *bool  `json:"priority"`
	Global   *bool  `json:"global"`
}

type Evidence struct {
	Access   *WorkspaceAccess `json:"workspace_access,omitempty"`
	Identity string           `json:"identity,omitempty"`
	State    *StateVersion    `json:"state,omitempty"`
	History  []StateVersion   `json:"history,omitempty"`
	Owner    string           `json:"owner,omitempty"`
	Problem  string           `json:"problem,omitempty"`
	Revision string           `json:"revision"`
	Digest   string           `json:"digest"`
	Objects  []Object         `json:"objects"`
	Snapshot []byte           `json:"snapshot,omitempty"`
}
type Object struct {
	Component string `json:"component"`
	Address   string `json:"address"`
}

type Request struct {
	History         bool      `json:"history,omitempty"`
	Archive         string    `json:"archive,omitempty"`
	Action          string    `json:"action,omitempty"`
	Reason          string    `json:"reason,omitempty"`
	Owner           string    `json:"owner,omitempty"`
	Organization    string    `json:"organization"`
	Selection       Selection `json:"selection"`
	IncludeSnapshot bool      `json:"include_snapshot"`
}
