package ai

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels for the schema fields these tests read.
var _ = schema.AISettings{SendContext: true, PromptOnSend: true}

const (
	// Secret-looking values written into test stack files. None of them is a real credential.
	testAWSAccessKeyID = "AKIAIOSFODNN7EXAMPLE"
	testGitHubToken    = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	testPassword       = "hunter2-plaintext-password"
	// A value with no recognizable shape: only masked because it is registered as a secret.
	testRegisteredSecret = "registered-only-value-7f3c9a1e5b"
	// PEM armor lines of a fake RSA key, split so secret scanners do not flag the test source.
	testPEMBegin = "-----BEGIN " + "RSA PRIVATE KEY-----"
	testPEMEnd   = "-----END " + "RSA PRIVATE KEY-----"
	// PEM armor lines of a fake key with no algorithm prefix, split for the same reason.
	testPEMBeginPlain = "-----BEGIN " + "PRIVATE KEY-----"
	testPEMEndPlain   = "-----END " + "PRIVATE KEY-----"
)

// secretStackContent is a stack manifest that mixes secrets with ordinary settings.
const secretStackContent = `vars:
  region: us-east-2
  name: vpc
  aws_access_key_id: ` + testAWSAccessKeyID + `
  github_token_value: ` + testGitHubToken + `
  password: ` + testPassword + `
  endpoint_suffix: ` + testRegisteredSecret + `
`

// assertNoRawSecrets fails when any test secret reaches the gathered context.
func assertNoRawSecrets(t *testing.T, gathered string) {
	t.Helper()

	for _, secret := range []string{testAWSAccessKeyID, testGitHubToken, testPassword, testRegisteredSecret} {
		assert.NotContains(t, gathered, secret)
	}
	// Ordinary settings are still sent, so the context stays useful.
	assert.Contains(t, gathered, "region: us-east-2")
	assert.Contains(t, gathered, "name: vpc")
}

func TestGatherStackContext_RedactsSecrets(t *testing.T) {
	iolib.RegisterSecret(testRegisteredSecret)

	t.Run("legacy stack file path", func(t *testing.T) {
		tmpDir := t.TempDir()
		stacksDir := filepath.Join(tmpDir, "stacks")
		require.NoError(t, os.MkdirAll(stacksDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "prod.yaml"), []byte(secretStackContent), 0o600))

		atmosConfig := &schema.AtmosConfiguration{
			BasePath: tmpDir,
			Stacks:   schema.Stacks{BasePath: "stacks"},
		}

		gathered, err := GatherStackContext(atmosConfig)

		require.NoError(t, err)
		require.Contains(t, gathered, "=== Atmos Stack Configurations ===")
		assertNoRawSecrets(t, gathered)
	})

	t.Run("automatic discovery path", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "prod.yaml"), []byte(secretStackContent), 0o600))

		atmosConfig := &schema.AtmosConfiguration{
			BasePath: tmpDir,
			Stacks:   schema.Stacks{BasePath: "stacks"},
			AI: schema.AISettings{
				Context: schema.AIContextSettings{
					Enabled:     true,
					AutoInclude: []string{"*.yaml"},
					MaxFiles:    10,
					MaxSizeMB:   1,
				},
			},
		}

		gathered, err := GatherStackContext(atmosConfig)

		require.NoError(t, err)
		require.Contains(t, gathered, "Project Files Context")
		assertNoRawSecrets(t, gathered)
	})
}

func TestGatherStackContext_KeepsContentWithoutSecrets(t *testing.T) {
	tmpDir := t.TempDir()
	stacksDir := filepath.Join(tmpDir, "stacks")
	require.NoError(t, os.MkdirAll(stacksDir, 0o755))
	content := "vars:\n  region: us-east-2\n  name: vpc\n  cidr_block: 10.0.0.0/16\n"
	require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "dev.yaml"), []byte(content), 0o600))

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tmpDir,
		Stacks:   schema.Stacks{BasePath: "stacks"},
	}

	gathered, err := GatherStackContext(atmosConfig)

	require.NoError(t, err)
	assert.Contains(t, gathered, content)
	assert.NotContains(t, gathered, "MASKED")
}

func TestRedactSecrets(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		contains    []string
		notContains []string
	}{
		{
			name:        "AWS access key ID",
			input:       "key: " + testAWSAccessKeyID,
			contains:    []string{"AKIA****************"},
			notContains: []string{testAWSAccessKeyID},
		},
		{
			name:        "GitHub token",
			input:       "value: " + testGitHubToken,
			contains:    []string{"ghp_****************"},
			notContains: []string{testGitHubToken},
		},
		{
			name:        "private key header",
			input:       testPEMBegin,
			contains:    []string{"-----BEGIN *** PRIVATE KEY-----"},
			notContains: []string{"RSA PRIVATE KEY"},
		},
		{
			name:        "complete private key block",
			input:       "key: |\n  " + testPEMBegin + "\n  MIIEvgIBADANBgkqhkiG9w0BAQEF\n  " + testPEMEnd + "\nregion: us-east-2",
			contains:    []string{"-----BEGIN *** PRIVATE KEY-----", "-----END *** PRIVATE KEY-----", "region: us-east-2"},
			notContains: []string{"MIIEvgIBADANBgkqhkiG9w0BAQEF"},
		},
		{
			name:        "complete private key block without algorithm prefix",
			input:       "key: |\n  " + testPEMBeginPlain + "\n  MIIEvgIBADANBgkqhkiG9w0BAQEF\n  " + testPEMEndPlain + "\nregion: us-east-2",
			contains:    []string{"-----BEGIN *** PRIVATE KEY-----", "-----END *** PRIVATE KEY-----", "region: us-east-2"},
			notContains: []string{"MIIEvgIBADANBgkqhkiG9w0BAQEF"},
		},
		{
			name:        "unquoted password with spaces",
			input:       "password: correct horse battery staple\nregion: us-east-2",
			contains:    []string{`password: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"horse", "battery", "staple"},
		},
		{
			name:        "suffixed secret key scalar",
			input:       "db_password_value: unregistered-sentinel\nregion: us-east-2",
			contains:    []string{`db_password_value: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"unregistered-sentinel"},
		},
		{
			name:        "suffixed secret key block scalar",
			input:       "db_password_value: |\n  unregistered-sentinel\nregion: us-east-2",
			contains:    []string{`db_password_value: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"unregistered-sentinel"},
		},
		{
			name:        "block scalar header with trailing comment",
			input:       "db:\n  password: | # application credential\n    sentinel-block-body\n  host: db.example.com",
			contains:    []string{`password: "***MASKED***"`, "  host: db.example.com"},
			notContains: []string{"sentinel-block-body"},
		},
		{
			name:        "CRLF block scalar",
			input:       "password: |\r\n  sentinel-block-body\r\nregion: us-east-2\r\n",
			contains:    []string{`password: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-block-body"},
		},
		{
			name:        "CRLF heredoc",
			input:       "password = <<EOT\r\nsentinel-heredoc-body\r\nEOT\r\nregion = \"us-east-2\"\r\n",
			contains:    []string{`password: "***MASKED***"`, `region = "us-east-2"`},
			notContains: []string{"sentinel-heredoc-body"},
		},
		{
			name:        "indented heredoc password",
			input:       "password = <<-EOT\n  sentinel-heredoc-body\n  second-line\nEOT\nregion = \"us-east-2\"",
			contains:    []string{`password: "***MASKED***"`, `region = "us-east-2"`},
			notContains: []string{"sentinel-heredoc-body", "second-line", "EOT"},
		},
		{
			name:        "flush heredoc secret keeps following lines",
			input:       "resource \"x\" \"y\" {\n  db_secret = <<EOT\nsentinel-heredoc-body\nEOT\n  name = \"keep\"\n}",
			contains:    []string{`db_secret: "***MASKED***"`, `name = "keep"`, "}"},
			notContains: []string{"sentinel-heredoc-body"},
		},
		{
			name:        "unterminated heredoc is masked to the end",
			input:       "token = <<EOT\nsentinel-heredoc-body",
			contains:    []string{`token: "***MASKED***"`},
			notContains: []string{"sentinel-heredoc-body"},
		},
		{
			name:        "quoted password with spaces",
			input:       `password: "correct horse battery staple"` + "\nregion: us-east-2",
			contains:    []string{`password: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"horse", "staple"},
		},
		{
			name:        "single-quoted password with spaces",
			input:       "password: 'two words'",
			contains:    []string{`password: "***MASKED***"`},
			notContains: []string{"words"},
		},
		{
			name:        "block scalar password",
			input:       "db:\n  password: |\n    line-one-secret\n    line-two-secret\n  host: db.example.com\nregion: us-east-2",
			contains:    []string{`password: "***MASKED***"`, "  host: db.example.com", "region: us-east-2"},
			notContains: []string{"line-one-secret", "line-two-secret"},
		},
		{
			name:        "folded block scalar with compound key and space before colon",
			input:       "db:\n  master_password  : >-\n    folded-secret\n  host: db.example.com",
			contains:    []string{`  master_password: "***MASKED***"`, "  host: db.example.com"},
			notContains: []string{"folded-secret", "master_password  :"},
		},
		{
			name:        "JSON null secret keeps sibling fields",
			input:       `{"password": null, "region": "us-east-2", "name": "vpc"}`,
			contains:    []string{`"password": "***MASKED***"`, `"region": "us-east-2"`, `"name": "vpc"`},
			notContains: []string{"null"},
		},
		{
			name:        "JSON number secret keeps sibling fields",
			input:       `{"password": 918273645, "region": "us-east-2"}`,
			contains:    []string{`"password": "***MASKED***"`, `"region": "us-east-2"`},
			notContains: []string{"918273645"},
		},
		{
			name:        "JSON boolean secret keeps sibling fields",
			input:       `{"token": true, "region": "us-east-2"}`,
			contains:    []string{`"token": "***MASKED***"`, `"region": "us-east-2"`},
			notContains: []string{"true"},
		},
		{
			name:        "JSON last number secret keeps closing brace",
			input:       `{"region": "us-east-2", "password": 918273645}`,
			contains:    []string{`"password": "***MASKED***"}`, `"region": "us-east-2"`},
			notContains: []string{"918273645"},
		},
		{
			name:        "YAML number followed by words is fully masked",
			input:       "password: 918273645, extra words\nregion: us-east-2",
			contains:    []string{`password: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"918273645", "extra", "words"},
		},
		{
			name:        "YAML list under secret key",
			input:       "vars:\n  api_keys:\n    - sentinel-one\n    - sentinel-two\n  region: us-east-2",
			contains:    []string{`  api_keys: "***MASKED***"`, "  region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "YAML list at the key indentation under secret key",
			input:       "api_keys:\n- sentinel-one\n- sentinel-two\nregion: us-east-2",
			contains:    []string{`api_keys: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "YAML nested mapping under secret key",
			input:       "secrets:\n  first: sentinel-one\n  nested:\n    second: sentinel-two\nregion: us-east-2",
			contains:    []string{`secrets: "***MASKED***"`, "region: us-east-2"},
			notContains: []string{"sentinel-one", "sentinel-two", "first", "nested"},
		},
		{
			name:        "multiline JSON array under secret key",
			input:       "{\n  \"api_keys\": [\n    \"sentinel-one\",\n    \"sentinel-two\"\n  ],\n  \"region\": \"us-east-2\"\n}",
			contains:    []string{`"api_keys": "***MASKED***"`, `"region": "us-east-2"`},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "multiline JSON object under secret key",
			input:       "{\n  \"secrets\": {\n    \"a\": \"sentinel-one\",\n    \"b\": {\"c\": \"sentinel-two]}\"}\n  },\n  \"region\": \"us-east-2\"\n}",
			contains:    []string{`"secrets": "***MASKED***"`, `"region": "us-east-2"`},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "inline JSON array under secret key keeps sibling fields",
			input:       `{"api_keys": ["sentinel-one", "sentinel-two"], "region": "us-east-2"}`,
			contains:    []string{`"api_keys": "***MASKED***"`, `"region": "us-east-2"`},
			notContains: []string{"sentinel-one", "sentinel-two"},
		},
		{
			name:        "unterminated JSON collection under secret key is masked to the end",
			input:       "{\"api_keys\": [\"sentinel-one\",",
			contains:    []string{`"api_keys": "***MASKED***"`},
			notContains: []string{"sentinel-one"},
		},
		{
			name:     "ordinary list is unchanged",
			input:    "regions:\n  - us-east-1\n  - us-east-2\nname: vpc",
			contains: []string{"regions:\n  - us-east-1\n  - us-east-2\nname: vpc"},
		},
		{
			name:        "password field",
			input:       "password: " + testPassword,
			contains:    []string{`password: "***MASKED***"`},
			notContains: []string{testPassword},
		},
		{
			name:     "ordinary text is unchanged",
			input:    "region: us-east-2\nname: vpc",
			contains: []string{"region: us-east-2\nname: vpc"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RedactSecrets(tt.input)

			for _, expected := range tt.contains {
				assert.Contains(t, result, expected)
			}
			for _, unexpected := range tt.notContains {
				assert.NotContains(t, result, unexpected)
			}
		})
	}
}

// stubConsent replaces the consent prompt for one test and records whether it was shown.
func stubConsent(t *testing.T, consent bool, err error) *bool {
	t.Helper()

	asked := false
	original := consentPrompt
	consentPrompt = func() (bool, error) {
		asked = true
		return consent, err
	}
	t.Cleanup(func() { consentPrompt = original })
	return &asked
}

func TestShouldSendContext(t *testing.T) {
	tests := []struct {
		name         string
		sendContext  bool
		promptOnSend bool
		consent      bool
		consentErr   error
		wantSend     bool
		wantErr      error
		wantAsked    bool
	}{
		{name: "send_context off sends nothing and never asks"},
		{name: "prompt_on_send alone does not turn sending on", promptOnSend: true},
		{name: "send_context on without prompt_on_send sends", sendContext: true, wantSend: true},
		{
			name: "prompt_on_send asks and sends on consent", sendContext: true, promptOnSend: true,
			consent: true, wantSend: true, wantAsked: true,
		},
		{
			name: "prompt_on_send asks and sends nothing when declined", sendContext: true, promptOnSend: true,
			wantAsked: true,
		},
		{
			name: "prompt_on_send without a terminal sends nothing", sendContext: true, promptOnSend: true,
			consentErr: errUtils.ErrInteractiveNotAvailable, wantErr: errUtils.ErrInteractiveNotAvailable, wantAsked: true,
		},
		{
			name: "aborted prompt is reported", sendContext: true, promptOnSend: true,
			consentErr: errUtils.ErrUserAborted, wantErr: errUtils.ErrUserAborted, wantAsked: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asked := stubConsent(t, tt.consent, tt.consentErr)
			atmosConfig := &schema.AtmosConfiguration{
				AI: schema.AISettings{SendContext: tt.sendContext, PromptOnSend: tt.promptOnSend},
			}

			send, err := ShouldSendContext(atmosConfig)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantSend, send)
			assert.Equal(t, tt.wantAsked, *asked)
		})
	}
}

func TestShouldSendContext_NilConfig(t *testing.T) {
	asked := stubConsent(t, true, nil)

	send, err := ShouldSendContext(nil)

	require.NoError(t, err)
	assert.False(t, send)
	assert.False(t, *asked)
}
