package manifest

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHCLDeclarationPositions(t *testing.T) {
	docs, err := DecodeHCL("deploy.atmos.hcl", "\nstack \"dev\" {\n  vars { weight = 1.5 }\n}\n")
	require.NoError(t, err)
	require.Equal(t, 3, docs[0].Positions["vars.weight"].Line)
	require.Equal(t, 1.5, docs[0].Config["vars"].(map[string]any)["weight"])
	docs, err = DecodeHCL("catalog.atmos.hcl", "import = [\n  { path = \"base\" }\n]")
	require.NoError(t, err)
	require.Equal(t, 2, docs[0].Positions["import[0].path"].Line)
	_, err = DecodeHCL("deploy.atmos.hcl", "stack \"dev\" {}\nstack \"dev\" {}")
	require.ErrorContains(t, err, "deploy.atmos.hcl:2")
	require.ErrorContains(t, err, "first declared at deploy.atmos.hcl:1")
}
