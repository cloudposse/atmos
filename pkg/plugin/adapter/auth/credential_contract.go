package auth

import (
	"regexp"
	"slices"

	"github.com/cloudposse/atmos/pkg/auth/types"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
)

// CredentialContract exposes the provider's statically validated output types.
//
//nolint:lintroller // Static metadata accessor without I/O.
func (p *provider) CredentialContract() types.CredentialContract {
	return types.CredentialContract{Produces: slices.Clone(p.definition.Outputs)}
}

// CredentialContract exposes the identity's accepted and produced envelope types.
//
//nolint:lintroller // Static metadata accessor without I/O.
func (i *identity) CredentialContract() types.CredentialContract {
	return types.CredentialContract{Accepts: slices.Clone(i.accepts), Produces: slices.Clone(i.definition.Outputs)}
}

// Target identifiers are bounded and may not contain whitespace, control characters,
// or arbitrary structured credential data.
var targetIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,255}$`)

func (d *Definition) decodeCredentialHandoff(envelope *pluginv1.Credentials, source string) (types.ICredentials, error) {
	creds, err := d.Credentials.Decode(envelope, d.Outputs)
	if err != nil {
		return nil, err
	}
	// Do not attach plugin assertions to built-in credential representations.
	if pluginCreds, ok := creds.(*types.PluginCredentials); ok {
		target := envelope.GetVerifiedTarget()
		if targetIdentifier.MatchString(source) && targetIdentifier.MatchString(target.GetKind()) &&
			targetIdentifier.MatchString(target.GetId()) {
			pluginCreds.VerifiedTarget = &types.VerifiedCredentialTarget{Source: source, Kind: target.GetKind(), ID: target.GetId()}
		}
	}
	return creds, nil
}
