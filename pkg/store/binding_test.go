package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

// sliceResolver is a resolver whose dynamic type cannot be compared with ==.
type sliceResolver []int

func (sliceResolver) ResolveAWSAuthContext(context.Context, string) (*AWSAuthConfig, error) {
	return nil, nil
}

func (sliceResolver) ResolveAzureAuthContext(context.Context, string) (*AzureAuthConfig, error) {
	return nil, nil
}

func (sliceResolver) ResolveGCPAuthContext(context.Context, string) (*GCPAuthConfig, error) {
	return nil, nil
}

func TestRebind(t *testing.T) {
	ctrl := gomock.NewController(t)
	first := NewMockAuthContextResolver(ctrl)
	second := NewMockAuthContextResolver(ctrl)

	// A comparable wrapper type around an uncomparable value: the type passes a
	// type-level comparability check, but == on the values panics.
	wrapped := struct{ AuthContextResolver }{sliceResolver{1}}

	tests := []struct {
		name         string
		identity     string
		current      AuthContextResolver
		newIdentity  string
		resolver     AuthContextResolver
		wantIdentity string
		wantReset    bool
	}{
		{"new identity", "audit", first, "logs", first, "logs", true},
		{"same identity, same resolver", "audit", first, "audit", first, "audit", false},
		{"same identity, new resolver", "audit", first, "audit", second, "audit", true},
		{"empty name keeps identity, new resolver", "audit", first, "", second, "audit", true},
		{"empty name keeps identity, same resolver", "audit", first, "", first, "audit", false},
		{"no identity ignores resolver", "", first, "", second, "", false},
		{"no resolver before or after", "audit", nil, "audit", nil, "audit", false},
		{"resolver added", "audit", nil, "audit", first, "audit", true},
		{"resolver removed", "audit", first, "audit", nil, "audit", true},
		{"uncomparable resolver", "audit", sliceResolver{1}, "audit", sliceResolver{1}, "audit", true},
		{"comparable wrapper of an uncomparable resolver", "audit", wrapped, "audit", wrapped, "audit", true},
		{"pointer resolver, same pointer", "audit", first, "audit", first, "audit", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			identity, reset := Rebind(tt.identity, tt.current, tt.newIdentity, tt.resolver)
			assert.Equal(t, tt.wantIdentity, identity)
			assert.Equal(t, tt.wantReset, reset)
		})
	}
}
