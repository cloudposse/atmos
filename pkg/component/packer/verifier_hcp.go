package packer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	hcpidentity "github.com/cloudposse/atmos/pkg/auth/identities/hcp"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	hcpAPIBase        = "https://api.cloud.hashicorp.com"
	hcpRequestTimeout = 30 * time.Second
	maxHCPAnswer      = 4 << 20
)

// hcpVerifier confirms in HCP Packer that the channel of the component publishes the artifact. The
// service principal comes from HCP_CLIENT_ID and HCP_CLIENT_SECRET, which the `hcp/service-principal`
// identity of the source component sets for the read. There is no HCP SDK: the calls are plain HTTP.
type hcpVerifier struct {
	apiBase  string
	tokenURL string
	client   *http.Client
}

func init() {
	RegisterVerifier(builderHCP, &hcpVerifier{apiBase: hcpAPIBase, tokenURL: hcpidentity.DefaultTokenURL, client: &http.Client{Timeout: hcpRequestTimeout}})
}

// Verify reads the channel and looks for the artifact ID among the values it returns.
func (v *hcpVerifier) Verify(ctx context.Context, artifact Artifact) error {
	defer perf.Track(nil, "packer.hcpVerifier.Verify")()

	if artifact.HCP == nil || artifact.HCP.Bucket == "" || artifact.HCP.Channel == "" {
		return fmt.Errorf("%w: `output.hcp_packer` needs `bucket` and `channel`", errUtils.ErrInvalidComponent)
	}
	//nolint:forbidigo // HCP clients read these exact variables; the identity of the source component sets them.
	org, project := os.Getenv("HCP_ORGANIZATION_ID"), os.Getenv("HCP_PROJECT_ID")
	if org == "" || project == "" {
		return errUtils.Build(errUtils.ErrAuthenticationFailed).
			WithExplanation("HCP Packer needs the organization and the project.").
			WithHint("Set `organization_id` and `project_id` in the `hcp/service-principal` identity of the source component.").Err()
	}
	token, err := v.token(ctx)
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/packer/2023-01-01/organizations/%s/projects/%s/buckets/%s/channels/%s",
		v.apiBase, url.PathEscape(org), url.PathEscape(project), url.PathEscape(artifact.HCP.Bucket), url.PathEscape(artifact.HCP.Channel))
	body, status, err := v.get(ctx, endpoint, token)
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusNotFound:
		return notFound(artifact, fmt.Sprintf("HCP Packer channel %s/%s", artifact.HCP.Bucket, artifact.HCP.Channel))
	case status != http.StatusOK:
		return fmt.Errorf("HCP Packer answered %d for channel %s/%s", status, artifact.HCP.Bucket, artifact.HCP.Channel)
	}
	var document any
	if err := json.Unmarshal(body, &document); err != nil {
		return fmt.Errorf("%w: parse the HCP Packer answer: %w", errUtils.ErrInvalidComponent, err)
	}
	if !containsArtifact(document, artifact.ID) {
		return notFound(artifact, fmt.Sprintf("HCP Packer channel %s/%s", artifact.HCP.Bucket, artifact.HCP.Channel))
	}
	return nil
}

func (v *hcpVerifier) token(ctx context.Context) (string, error) {
	//nolint:forbidigo // HCP clients read these exact variables; the identity of the source component sets them.
	id, secret := os.Getenv("HCP_CLIENT_ID"), os.Getenv("HCP_CLIENT_SECRET")
	if id == "" || secret == "" {
		return "", errUtils.Build(errUtils.ErrAuthenticationFailed).
			WithExplanation("HCP Packer needs a service principal.").
			WithHint("Give the source component an `auth` section with an `hcp/service-principal` identity.").Err()
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {id}, "client_secret": {secret}, "audience": {hcpidentity.Audience}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: %w", errUtils.ErrAuthenticationFailed, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := v.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: HCP token request: %w", errUtils.ErrAuthenticationFailed, err)
	}
	defer resp.Body.Close()
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&token) != nil || token.AccessToken == "" {
		return "", fmt.Errorf("%w: HCP token endpoint answered %s", errUtils.ErrAuthenticationFailed, resp.Status)
	}
	return token.AccessToken, nil
}

func (v *hcpVerifier) get(ctx context.Context, endpoint, token string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("HCP Packer request: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxHCPAnswer))
	if err != nil {
		return nil, 0, fmt.Errorf("read the HCP Packer answer: %w", err)
	}
	return data, resp.StatusCode, nil
}

// containsArtifact walks the JSON answer for a string that is the artifact ID, or that is the AMI of a
// `region:ami-id` artifact. The channel answer nests the images under the version and its builds.
func containsArtifact(node any, id string) bool {
	targets := map[string]bool{id: true}
	for _, pair := range strings.Split(id, ",") {
		if _, ami, ok := strings.Cut(strings.TrimSpace(pair), ":"); ok {
			targets[ami] = true
		}
	}
	var walk func(any) bool
	walk = func(n any) bool {
		switch value := n.(type) {
		case string:
			return targets[value]
		case map[string]any:
			for _, child := range value {
				if walk(child) {
					return true
				}
			}
		case []any:
			for _, child := range value {
				if walk(child) {
					return true
				}
			}
		}
		return false
	}
	return walk(node)
}
