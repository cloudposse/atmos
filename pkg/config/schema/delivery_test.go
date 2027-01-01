package configschema

import (
	"bytes"
	"testing"

	stjsonschema "github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/stretchr/testify/require"
)

func TestCredentialDeliverySchema(t *testing.T) {
	compiler := stjsonschema.NewCompiler()
	require.NoError(t, compiler.AddResource("atmos-config.json", bytes.NewReader(generatedSchema(t))))
	credentials, err := compiler.Compile("atmos-config.json#/$defs/Identity/properties/credentials")
	require.NoError(t, err)
	for _, value := range []any{"profile", "env", "!env DELIVERY"} {
		require.NoError(t, credentials.Validate(map[string]any{"delivery": value, "region": "eu-west-1"}))
	}
	require.NoError(t, credentials.Validate("!env CREDENTIALS_CONFIG"))
	require.NoError(t, credentials.Validate(map[string]any{"region": "eu-west-1"}))
	// An empty value means unset; the runtime resolves it to the default profile delivery.
	require.NoError(t, credentials.Validate(map[string]any{"delivery": nil}))
	for _, value := range []any{true, 123, "ENV", "other"} {
		require.Error(t, credentials.Validate(map[string]any{"delivery": value}))
	}
}
