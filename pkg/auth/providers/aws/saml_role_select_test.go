package aws

import (
	"context"
	"strings"
	"testing"

	cockroachErrors "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/providers/aws/saml2aws"
)

const (
	testSAMLPrincipal     = "arn:aws:iam::123:saml-provider/idp"
	testSAMLRoleProd      = "arn:aws:iam::123:role/Prod"
	testSAMLRoleDev       = "arn:aws:iam::123:role/Dev"
	testSAMLRoleDevAccess = "arn:aws:iam::123:role/DevAccess"
)

func testSAMLRoles() []*saml2aws.AWSRole {
	return []*saml2aws.AWSRole{
		{RoleARN: testSAMLRoleProd, PrincipalARN: testSAMLPrincipal},
		{RoleARN: testSAMLRoleDevAccess, PrincipalARN: testSAMLPrincipal},
		{RoleARN: testSAMLRoleDev, PrincipalARN: testSAMLPrincipal},
	}
}

func TestSAMLProvider_selectRole(t *testing.T) {
	tests := []struct {
		name     string
		hint     string
		roles    []*saml2aws.AWSRole
		wantRole string
		wantErr  error
	}{
		{
			name:     "exact ARN match wins over roles listed before it",
			hint:     testSAMLRoleDev,
			roles:    testSAMLRoles(),
			wantRole: testSAMLRoleDev,
		},
		{
			name:     "exact ARN match ignores case",
			hint:     "arn:aws:iam::123:role/devaccess",
			roles:    testSAMLRoles(),
			wantRole: testSAMLRoleDevAccess,
		},
		{
			name:     "surrounding whitespace is ignored",
			hint:     "  " + testSAMLRoleProd + "  ",
			roles:    testSAMLRoles(),
			wantRole: testSAMLRoleProd,
		},
		{
			name:    "a role that is not in the assertion fails instead of assuming the first role",
			hint:    "arn:aws:iam::123:role/Nonexistent",
			roles:   testSAMLRoles(),
			wantErr: errUtils.ErrSAMLRoleNotInAssertion,
		},
		{
			name:    "a partial role name does not match a longer ARN",
			hint:    "dev",
			roles:   testSAMLRoles(),
			wantErr: errUtils.ErrSAMLRoleNotInAssertion,
		},
		{
			name:    "a bare role name does not match the ARN",
			hint:    "DevAccess",
			roles:   testSAMLRoles(),
			wantErr: errUtils.ErrSAMLRoleNotInAssertion,
		},
		{
			name:    "an ARN prefix does not match a longer role ARN",
			hint:    "arn:aws:iam::123:role/Dev",
			roles:   []*saml2aws.AWSRole{{RoleARN: testSAMLRoleDevAccess, PrincipalARN: testSAMLPrincipal}},
			wantErr: errUtils.ErrSAMLRoleNotInAssertion,
		},
		{
			name:    "the SAML principal ARN is not a role",
			hint:    testSAMLPrincipal,
			roles:   testSAMLRoles(),
			wantErr: errUtils.ErrSAMLRoleNotInAssertion,
		},
		{
			name:    "configured role with no roles in the assertion fails",
			hint:    testSAMLRoleDev,
			roles:   []*saml2aws.AWSRole{},
			wantErr: errUtils.ErrSAMLRoleNotInAssertion,
		},
		{
			name:     "no configured role selects the first role",
			hint:     "",
			roles:    testSAMLRoles(),
			wantRole: testSAMLRoleProd,
		},
		{
			name:    "no configured role and no roles fails",
			hint:    "",
			roles:   nil,
			wantErr: errUtils.ErrSAMLRoleNotInAssertion,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sp := &samlProvider{RoleToAssumeFromAssertion: tt.hint}
			sel, err := sp.selectRole(tt.roles)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, sel)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, sel)
			assert.Equal(t, tt.wantRole, sel.RoleARN)
		})
	}
}

// The error for an unmatched role names the configured role and lists every role the assertion offers.
func TestSAMLProvider_selectRole_ErrorListsAvailableRoles(t *testing.T) {
	sp := &samlProvider{RoleToAssumeFromAssertion: "arn:aws:iam::123:role/Missing"}

	_, err := sp.selectRole(testSAMLRoles())
	require.ErrorIs(t, err, errUtils.ErrSAMLRoleNotInAssertion)

	joined := strings.Join(cockroachErrors.GetAllHints(err), "\n")
	assert.Contains(t, joined, testSAMLRoleProd)
	assert.Contains(t, joined, testSAMLRoleDevAccess)
	assert.Contains(t, joined, testSAMLRoleDev)
	assert.Contains(t, joined, "assume_role")
	assert.Contains(t, err.Error(), "arn:aws:iam::123:role/Missing")
}

// Authenticate fails with the role hints intact when the configured role is not in the assertion.
func TestSAMLProviderAuthenticate_RoleNotInAssertionKeepsHints(t *testing.T) {
	p := newAuthTestProvider(t, nil)
	p.RoleToAssumeFromAssertion = "arn:aws:iam::123123123123:role/Missing"
	captureNewSAMLClient(t, stubSAMLClient{assertion: validAssertionB64(t)}, nil)

	creds, err := p.Authenticate(context.Background())
	require.ErrorIs(t, err, errUtils.ErrAuthenticationFailed)
	require.ErrorIs(t, err, errUtils.ErrSAMLRoleNotInAssertion)
	assert.Nil(t, creds)

	joined := strings.Join(cockroachErrors.GetAllHints(err), "\n")
	assert.Contains(t, joined, "arn:aws:iam::123123123123:role/AWS-Admin-CloudOPSBuild")
	assert.Contains(t, joined, "arn:aws:iam::123123123123:role/AWS-Admin-CloudOPSNonProd")
}
