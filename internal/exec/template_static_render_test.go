package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// A static render keeps local interpolation but rejects Gomplate functions that read live data.
func TestRenderTemplatePass_StaticTemplatesOnly(t *testing.T) {
	newPass := func(text string, static bool) *templatePass {
		cfg := &schema.AtmosConfiguration{}
		cfg.Templates.Settings.Gomplate.Enabled = true
		cfg.Templates.Settings.Sprig.Enabled = true
		return &templatePass{
			atmosConfig:         cfg,
			configAndStacksInfo: &schema.ConfigAndStacksInfo{StaticTemplatesOnly: static},
			templateSettings:    &cfg.Templates.Settings,
			name:                "static-test",
			text:                text,
			data:                map[string]any{"vars": map[string]any{"name": "demo"}},
		}
	}

	t.Run("local interpolation is rendered", func(t *testing.T) {
		out, err := renderTemplatePass(newPass(`{{ .vars.name | upper }}`, true))
		require.NoError(t, err)
		assert.Equal(t, "DEMO", out)
	})

	t.Run("pure net helpers still render", func(t *testing.T) {
		out, err := renderTemplatePass(newPass(`{{ net.ParseAddr "10.0.0.1" }}`, true))
		require.NoError(t, err)
		assert.Equal(t, "10.0.0.1", out)
		out, err = renderTemplatePass(newPass(`{{ (net.ParsePrefix "10.0.0.0/24").Bits }}`, true))
		require.NoError(t, err)
		assert.Equal(t, "24", out)
	})

	live := map[string]string{
		"ds":                  `{{ ds "https://example.invalid/data.json" }}`,
		"datasource":          `{{ datasource "https://example.invalid/data.json" }}`,
		"include":             `{{ include "https://example.invalid/data.txt" }}`,
		"datasourceReachable": `{{ datasourceReachable "https://example.invalid/data.json" }}`,
		"defineDatasource":    `{{ defineDatasource "x" "https://example.invalid/data.json" }}`,
		"aws":                 `{{ aws.EC2Region }}`,
		"ec2meta":             `{{ ec2meta "instance-id" }}`,
		"ec2dynamic":          `{{ ec2dynamic "instance-identity/document" }}`,
		"ec2tag":              `{{ ec2tag "Name" }}`,
		"ec2tags":             `{{ ec2tags }}`,
		"ec2region":           `{{ ec2region }}`,
		"net.LookupIP":        `{{ net.LookupIP "example.invalid" }}`,
		"net.LookupIPs":       `{{ net.LookupIPs "example.invalid" }}`,
		"net.LookupCNAME":     `{{ net.LookupCNAME "example.invalid" }}`,
		"net.LookupSRV":       `{{ net.LookupSRV "example.invalid" }}`,
		"net.LookupSRVs":      `{{ net.LookupSRVs "example.invalid" }}`,
		"net.LookupTXT":       `{{ net.LookupTXT "example.invalid" }}`,
	}
	for name, text := range live {
		t.Run("static render rejects "+name, func(t *testing.T) {
			_, err := renderTemplatePass(newPass(text, true))
			require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
		})
	}

	t.Run("a non-static render is not restricted by the static policy", func(t *testing.T) {
		_, err := renderTemplatePass(newPass(`{{ ds "undefined-alias" }}`, false))
		require.Error(t, err)
		assert.NotErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
		out, err := renderTemplatePass(newPass(`{{ net.ParseAddr "10.0.0.1" }}`, false))
		require.NoError(t, err)
		assert.Equal(t, "10.0.0.1", out)
	})
}
