// Package protocol defines discovery v1 metadata shared by the host and native sources.
package protocol

const (
	Capability = "migration.discovery"
	Version    = 1
	MaxSize    = 16 << 20
	// MaxEvidenceSize allows a base64-encoded MaxSize payload plus metadata.
	// Keep in sync with the standalone SDK migration stream.
	MaxEvidenceSize = 24 << 20
)

// Report describes observed metadata only. Complete refers to enumeration within scope.
type Report struct {
	Endpoint string `json:"endpoint"`
	Complete bool   `json:"complete"`
	Pages    int    `json:"pages"`
	Units    []Unit `json:"units"`
	Gaps     []Gap  `json:"gaps"`
}

// Unit is identified by kind and external ID within the source endpoint and organization.
// A revision is evidence about that unit, never an export or proof of ownership.
type Unit struct {
	Tags          []string       `json:"tags,omitempty"`
	Locked        *bool          `json:"locked,omitempty"`
	RunID         string         `json:"run_id,omitempty"`
	RunStatus     string         `json:"run_status,omitempty"`
	NoState       bool           `json:"no_state,omitempty"`
	Kind          string         `json:"kind"`
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Parent        string         `json:"parent,omitempty"`
	Revision      string         `json:"revision,omitempty"`
	Current       *bool          `json:"is_current,omitempty"`
	Status        string         `json:"status,omitempty"`
	Configuration *Configuration `json:"configuration,omitempty"`
}

// Configuration carries identifiers only. The repository is a slug, never a clone URL.
type Configuration struct {
	Repository    string `json:"repository,omitempty"`
	Directory     string `json:"directory,omitempty"`
	EngineVersion string `json:"engine_version,omitempty"`
	ExecutionMode string `json:"execution_mode,omitempty"`
}

type Gap struct {
	Scope string `json:"scope"`
	Code  string `json:"code"`
}
