package controller

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"

	core "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/version/resolver"
)

// Read only the repository's named Secret under the calling service account.
// Git receives the header only for this HTTPS URL, in the environment of the
// fetch process. Neither the remote URL nor the runner Pod contains credentials.
func gitEnvironment(ctx context.Context, reader client.Reader, namespace, address, secretName string) ([]string, error) {
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	remote, err := repositoryURL(address)
	if err != nil {
		return nil, err
	}
	if secretName == "" {
		return env, nil
	}
	if remote.Scheme != "https" {
		return nil, errUtils.ErrOperatorGitHTTPS
	}
	var secret core.Secret
	if err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: secretName}, &secret); err != nil {
		return nil, err
	}
	username, password := secret.Data[core.BasicAuthUsernameKey], secret.Data[core.BasicAuthPasswordKey]
	if secret.Type != core.SecretTypeBasicAuth || len(username) == 0 || len(password) == 0 {
		return nil, fmt.Errorf("%w: %q", errUtils.ErrOperatorGitCredentials, secretName)
	}
	header := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(string(username)+":"+string(password)))
	return append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http."+address+".extraHeader", "GIT_CONFIG_VALUE_0="+header), nil
}

func resolveSource(ctx context.Context, c client.Reader, namespace string, spec *repoSpec) (string, error) {
	ref := spec.Ref
	if ref.Commit != "" {
		if !commitSHA.MatchString(ref.Commit) {
			return "", errUtils.ErrOperatorSourceCommit
		}
		return ref.Commit, nil
	}
	var secret string
	if spec.SecretRef != nil {
		secret = spec.SecretRef.Name
	}
	env, err := gitEnvironment(ctx, c, namespace, spec.URL, secret)
	if err != nil {
		return "", err
	}
	patterns := []string{"refs/tags/*"}
	switch {
	case ref.Branch != "":
		patterns = []string{"refs/heads/" + ref.Branch}
	case ref.Tag != "":
		tag := "refs/tags/" + ref.Tag
		patterns = []string{tag, tag + "^{}"}
	}
	args := append([]string{"ls-remote", "--exit-code", "--", spec.URL}, patterns...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return selectRemoteRef(string(out), ref)
}

func selectRemoteRef(output string, ref sourceRef) (string, error) {
	refs := map[string]string{}
	var tags []resolver.Candidate
	for line := range strings.Lines(output) {
		fields := strings.Fields(line)
		if len(fields) != 2 || !commitSHA.MatchString(fields[0]) {
			return "", errUtils.ErrOperatorGitResponse
		}
		name := fields[1]
		refs[name] = fields[0]
		if tag, ok := strings.CutPrefix(name, "refs/tags/"); ok && !strings.HasSuffix(tag, "^{}") {
			tags = append(tags, resolver.Candidate{Version: tag})
		}
	}
	target := "refs/heads/" + ref.Branch
	if ref.Branch == "" {
		tag, err := selectTag(ref, tags)
		if err != nil {
			return "", err
		}
		target = "refs/tags/" + tag
		if peeled := refs[target+"^{}"]; peeled != "" {
			return peeled, nil
		}
	}
	if sha := refs[target]; sha != "" {
		return sha, nil
	}
	return "", fmt.Errorf("%w: %s", errUtils.ErrOperatorMissingRef, target)
}

func repositoryURL(address string) (*url.URL, error) {
	remote, err := url.Parse(address)
	if err != nil || remote.Host == "" || remote.User != nil || (remote.Scheme != "https" && remote.Scheme != "http" && remote.Scheme != "git") {
		return nil, errUtils.ErrOperatorRepositoryURL
	}
	return remote, nil
}

func selectTag(ref sourceRef, tags []resolver.Candidate) (string, error) {
	tag := ref.Tag
	if ref.Semver != "" {
		chosen, err := resolver.Select(tags, ref.Semver, nil, nil, true)
		if err != nil {
			return "", err
		}
		tag = chosen.Version
	}
	return tag, nil
}
