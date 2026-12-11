package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"k8s.io/client-go/rest"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	errUtils "github.com/cloudposse/atmos/errors"
)

type operatorSettings struct{ namespace, kubeconfig, context, identity, serviceAccount string }

func (s *operatorSettings) planner() string {
	if s.serviceAccount != "" {
		return s.serviceAccount
	}
	return "atmos-planner"
}

func parseSettings(raw map[string]any) (operatorSettings, error) {
	var s operatorSettings
	fields := map[string]*string{"namespace": &s.namespace, "context": &s.context, "kubeconfig": &s.kubeconfig, "identity": &s.identity, "planner_service_account": &s.serviceAccount}
	for key, value := range raw {
		dst := fields[key]
		v, ok := value.(string)
		if dst == nil || !ok {
			return s, fmt.Errorf("%w: invalid operator setting %q", errUtils.ErrPluginInvalidConfig, key)
		}
		*dst = v
	}
	return s, nil
}

// An explicit identity must authenticate the request. Static kubeconfig credentials
// or an unrelated exec helper cannot consume an Atmos identity.
func bindCallerIdentity(rc *rest.Config, identity, directory, profiles string) error {
	e := rc.ExecProvider
	if !hasIdentityProvider(rc) {
		return fmt.Errorf("%w: --identity requires an Atmos EKS, AKS or GKE exec-credential kubeconfig", errUtils.ErrInvalidArguments)
	}
	if identity == "false" || identity == "__SELECT__" {
		return fmt.Errorf("%w: supply a named caller identity", errUtils.ErrInvalidArguments)
	}
	e.Args = identityArgs(e.Args, identity)
	e.Env = slices.DeleteFunc(e.Env, func(v clientcmdapi.ExecEnvVar) bool {
		return v.Name == "ATMOS_IDENTITY" || v.Name == "ATMOS_CHDIR" || v.Name == "ATMOS_PROFILE"
	})
	e.Env = append(e.Env, clientcmdapi.ExecEnvVar{Name: "ATMOS_IDENTITY", Value: identity})
	if directory != "" {
		e.Env = append(e.Env, clientcmdapi.ExecEnvVar{Name: "ATMOS_CHDIR", Value: directory})
	}
	if profiles != "" {
		e.Env = append(e.Env, clientcmdapi.ExecEnvVar{Name: "ATMOS_PROFILE", Value: profiles})
	}
	return nil
}

func hasIdentityProvider(rc *rest.Config) bool {
	e := rc.ExecProvider
	return e != nil && isAtmosToken(e) && rc.BearerToken == "" && rc.BearerTokenFile == "" && rc.CertFile == "" && len(rc.CertData) == 0 && rc.Username == "" && rc.AuthProvider == nil
}

func identityArgs(original []string, identity string) []string {
	args := make([]string, 0, len(original)+1)
	for i := 0; i < len(original); i++ {
		if original[i] == "--identity" {
			i++
			continue
		}
		if strings.HasPrefix(original[i], "--identity=") {
			continue
		}
		args = append(args, original[i])
	}
	return append(args, "--identity="+identity)
}

func isAtmosToken(e *clientcmdapi.ExecConfig) bool {
	name := strings.TrimSuffix(filepath.Base(e.Command), ".exe")
	if name != "atmos" || len(e.Args) < 3 {
		return false
	}
	switch strings.Join(e.Args[:3], " ") {
	case "aws eks token", "azure aks token", "gcp gke token":
		return true
	}
	return false
}
