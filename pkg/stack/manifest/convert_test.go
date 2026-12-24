package manifest

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestConvertInvalidYAML(t *testing.T) {
	for _, tc := range []struct{ name, source, diagnostic string }{
		{"syntax", "vars: [", "yaml:"},
		{"scalar", "vars: {replicas: !!int invalid}", "cannot decode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Convert("broken.yaml", []byte(tc.source), "hcl")
			require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
			require.ErrorContains(t, err, "broken.yaml")
			require.ErrorContains(t, err, tc.diagnostic)
		})
	}

	_, err := Convert("empty.yaml", nil, "hcl")
	require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
	require.ErrorIs(t, err, io.EOF)
}

func TestConvertDigitStrings(t *testing.T) {
	t.Parallel()
	const src = `vars:
  values: [0901, 18446744073709551617, "0901", "18446744073709551617", 901, 0123, 1.5, true]
`
	hcl, err := Convert("dev.yaml", []byte(src), "hcl")
	require.NoError(t, err)
	docs, err := DecodeHCL("dev.atmos.hcl", string(hcl))
	require.NoError(t, err)
	want := map[string]any{"values": []any{"0901", "18446744073709551617", "0901", "18446744073709551617", 901, 83, 1.5, true}}
	require.Equal(t, want, docs[0].Config["vars"])
	roundTrip, err := Convert("dev.atmos.hcl", hcl, "yaml")
	require.NoError(t, err)
	var config map[string]any
	require.NoError(t, yaml.Unmarshal(roundTrip, &config))
	require.Equal(t, want, config["vars"])
}

func TestConvertKeyCollisions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ file, src, format, key string }{
		{"dev.yaml", "vars: {'e\u0301': one, 'é': two}", "hcl", "é"},
		{"dev.atmos.hcl", `vars = merge({region = 1, region = 2}, {})`, "yaml", "region"},
		{"dev.atmos.hcl", `vars = { region = "one", "region" = "two" }`, "yaml", "region"},
		{"dev.atmos.hcl", "vars = [{\"e\u0301\" = 1, \"é\" = 2}]", "yaml", "é"},
	} {
		data, err := Convert(tc.file, []byte(tc.src), tc.format)
		require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
		require.ErrorContains(t, err, tc.key)
		require.ErrorContains(t, err, tc.file)
		require.Empty(t, data)
	}
	ok, err := Convert("dev.yaml", []byte("vars: {é: one, e: two}"), "hcl")
	require.NoError(t, err)
	docs, err := DecodeHCL("dev.atmos.hcl", string(ok))
	require.NoError(t, err)
	require.Equal(t, map[string]any{"é": "one", "e": "two"}, docs[0].Config["vars"])
}

func TestDeclarationExportKeyCollision(t *testing.T) {
	t.Parallel()
	const src = "s=stack.new('dev')\ncomponent.new('api', stack=s, vars={'e\u0301': 'one', 'é': 'two'})"
	docs, err := DecodeNative(t.Context(), "dev.atmos.star", src, nil)
	require.NoError(t, err)
	data, err := Export(docs[0], "yaml")
	require.NoError(t, err)
	require.Contains(t, string(data), "e\u0301: one")
	require.Contains(t, string(data), "é: two")
	data, err = Export(docs[0], "hcl")
	require.ErrorContains(t, err, "é")
	require.Empty(t, data)
}
