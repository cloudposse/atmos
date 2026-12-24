package analyze

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Secret-looking values used by the masking tests. None of them is a real credential.
const (
	maskTestGitHubToken      = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	maskTestAccessKeyID      = "AKIAIOSFODNN7EXAMPLE"
	maskTestRegisteredSecret = "analysis-registered-value-4d8e2b6f1a"
)

// errMaskTestCommandFailed is the base error the failing command returns in these tests.
var errMaskTestCommandFailed = errUtils.ErrProcessWaitFailed

// assertPromptMasked fails when any test secret reaches the prompt sent to the provider.
func assertPromptMasked(t *testing.T, prompt string) {
	t.Helper()

	for _, secret := range []string{maskTestGitHubToken, maskTestAccessKeyID, maskTestRegisteredSecret} {
		assert.NotContains(t, prompt, secret)
	}
}

func TestAnalyzeOutput_MasksSecretsInPrompt(t *testing.T) {
	redirectToDevNull(t)
	iolib.RegisterSecret(maskTestRegisteredSecret)
	mock := &mockClient{response: "analysis"}
	withMockClient(t, mock, nil)

	cmdErr := fmt.Errorf("%w: token %s rejected", errMaskTestCommandFailed, maskTestGitHubToken)
	input := newInput(
		"atmos terraform plan vpc -s prod",
		"key "+maskTestAccessKeyID+" in use\nPlan: 1 to add",
		"endpoint "+maskTestRegisteredSecret+" unreachable",
		cmdErr,
		"",
	)

	AnalyzeOutput(&schema.AtmosConfiguration{}, input)

	require.True(t, mock.called)
	assertPromptMasked(t, mock.prompt)
	assert.Contains(t, mock.prompt, "Plan: 1 to add", "ordinary output is still sent")
	assert.Contains(t, mock.prompt, "rejected", "the rest of the error message is still sent")
}

func TestAnalyzeOutput_KeepsPromptWithoutSecrets(t *testing.T) {
	redirectToDevNull(t)
	mock := &mockClient{response: "analysis"}
	withMockClient(t, mock, nil)

	AnalyzeOutput(&schema.AtmosConfiguration{}, newInput("atmos terraform plan vpc -s prod", "Plan: 1 to add", "", nil, ""))

	require.True(t, mock.called)
	assert.Contains(t, mock.prompt, "atmos terraform plan vpc -s prod")
	assert.Contains(t, mock.prompt, "Plan: 1 to add")
	assert.NotContains(t, mock.prompt, "***")
}

func TestRunAnalysis_MasksCommandErrorSentToProvider(t *testing.T) {
	redirectToDevNull(t)
	withMockExit(t)
	mock := &mockClient{response: "analysis"}
	withMockClient(t, mock, nil)

	ctx := &Context{
		enabled:        true,
		commandName:    "atmos terraform apply",
		atmosConfig:    validAIConfig(),
		captureSession: &CaptureSession{stopped: true},
	}
	ctx.captureSession.stderrBuf.WriteString("Error: access denied")

	ctx.RunAnalysis(fmt.Errorf("%w: token %s rejected", errMaskTestCommandFailed, maskTestGitHubToken))

	require.True(t, mock.called)
	assertPromptMasked(t, mock.prompt)
	assert.Contains(t, mock.prompt, "access denied")
}

func TestBuildAnalysisPrompt_MasksSecretCrossingTruncationBoundary(t *testing.T) {
	iolib.RegisterSecret(maskTestRegisteredSecret)

	// Place the secret so the truncation cut falls inside it.
	const suffixLen = len("\n... (output truncated)")
	cutAt := maxOutputLength - suffixLen
	filler := strings.Repeat("x", cutAt-len(maskTestRegisteredSecret)/2)
	stdout := filler + maskTestRegisteredSecret + strings.Repeat("y", 1000)

	prompt := buildAnalysisPrompt(&AnalysisInput{CommandName: "atmos terraform plan", Stdout: stdout})

	require.NotEmpty(t, prompt)
	assert.NotContains(t, prompt, maskTestRegisteredSecret[:len(maskTestRegisteredSecret)/2], "no prefix of the secret reaches the provider")
}
