// Package output defines the cross-type component output contract: what a component type
// publishes, how another component reads it, and the per-command cache that keeps one lookup
// for each source component.
package output

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_reader.go -package=output

// KeyKind classifies a published key (FR-002b).
type KeyKind string

const (
	// KeyIdentifying keys identify the result. A read fails when one is missing.
	KeyIdentifying KeyKind = "identifying"
	// KeyMetadata keys describe the result and may come back empty.
	KeyMetadata KeyKind = "metadata"
	// KeyOther keys are optional keys beyond the mandatory set.
	KeyOther KeyKind = "other"
)

// ComponentRef names a source component in a stack.
type ComponentRef struct {
	Component string
	Stack     string
}

// Request carries everything a reader needs for one lookup. Section is the resolved component
// section from the stack, so a reader never loads stacks itself.
//
// Function is the YAML call that asked for the read, for messages.
type Request struct {
	Ref         ComponentRef
	Function    string
	Section     map[string]any
	AtmosConfig *schema.AtmosConfiguration
	StackInfo   *schema.ConfigAndStacksInfo
}

// String returns the reference in `component/stack` form for messages and placeholders.
func (r ComponentRef) String() string {
	return r.Component + "/" + r.Stack
}

// Value is one published output.
type Value struct {
	Value     any
	Sensitive bool
	Kind      KeyKind
	// Empty is true for a metadata key that the real system does not carry.
	Empty bool
}

// Set is the result of one lookup: every output of one component in one stack.
type Set struct {
	Component string
	Stack     string
	Type      string
	Values    map[string]Value
	ReadAt    time.Time
}

// Keys returns the published keys in sorted order.
func (s Set) Keys() []string {
	keys := make([]string, 0, len(s.Values))
	for k := range s.Values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Get returns the value of one key. An unknown key fails with ErrOutputKeyNotFound and names the
// key, the component and the published keys (FR-004). A metadata key that the real system does
// not carry fails with ErrOutputMetadataEmpty (FR-002b).
func (s Set) Get(key string) (any, error) {
	v, ok := s.Values[key]
	if !ok {
		return nil, fmt.Errorf("%w: key %q of component %q in stack %q; published keys: %s",
			errUtils.ErrOutputKeyNotFound, key, s.Component, s.Stack, strings.Join(s.Keys(), ", "))
	}
	if v.Kind == KeyMetadata && v.Empty {
		return nil, fmt.Errorf("%w: the real system does not carry %q for component %q in stack %q; "+
			"for an image, check that the build sets the matching label",
			errUtils.ErrOutputMetadataEmpty, key, s.Component, s.Stack)
	}
	return v.Value, nil
}

// Contract is the static list of keys that a component type publishes.
type Contract struct {
	Type        string
	Identifying []string
	Metadata    []string
}

// Reader reads the outputs of one component type from the real system. An implementation must not
// write any file or record (FR-007), must use the identity configured for the source component
// (FR-007d), and must stop when ctx is done.
type Reader interface {
	// Contract returns the static keys of the type.
	Contract() Contract

	// Read returns the outputs of one component in one stack. It returns ErrOutputNotFound when
	// the component has no output.
	Read(ctx context.Context, req *Request) (Set, error)
}
