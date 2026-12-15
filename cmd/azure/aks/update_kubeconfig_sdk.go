package aks

import (
	"context"
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	azureCloud "github.com/cloudposse/atmos/pkg/auth/cloud/azure"
	"github.com/cloudposse/atmos/pkg/auth/cloud/kube"
	"github.com/cloudposse/atmos/pkg/auth/credentials"
	"github.com/cloudposse/atmos/pkg/auth/integrations"
	"github.com/cloudposse/atmos/pkg/auth/realm"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/auth/validation"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// Package-level seams so the orchestration in this file (config load, auth-manager creation, AKS
// describe) can be unit-tested without a live Azure subscription. Overridden in tests; the same
// function-var pattern used in pkg/auth/integrations/azure/aks.go and token.go.
var (
	initCliConfig   = cfg.InitCliConfig
	newAuthManager  = auth.NewAuthManager
	newAKSClient    = azureCloud.NewAKSClient
	describeCluster = azureCloud.DescribeCluster
)

// executeAKSUpdateKubeconfigViaIntegration runs AKS kubeconfig update using a named integration.
// kubeconfigPath and alias are optional CLI overrides (empty means "use the integration's
// configured value") forwarded so --kubeconfig/--alias work on the integration path.
func executeAKSUpdateKubeconfigViaIntegration(integrationName, kubeconfigPath, alias string) error {
	defer perf.Track(nil, "aks.executeAKSUpdateKubeconfigViaIntegration")()

	// Load atmos config.
	atmosConfig, err := initCliConfig(schema.ConfigAndStacksInfo{}, false)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitConfig, err)
	}

	// Create auth manager.
	authStackInfo := &schema.ConfigAndStacksInfo{
		AuthContext: &schema.AuthContext{},
	}
	credStore := credentials.NewCredentialStoreWithConfig(&atmosConfig.Auth)
	validator := validation.NewValidator()

	mgr, err := newAuthManager(&atmosConfig.Auth, credStore, validator, authStackInfo, atmosConfig.CliConfigPath)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitializeAuthManager, err)
	}

	// Only azure/aks integrations write a kubeconfig; refuse any other kind (an
	// azure/acr login, for example) instead of running it.
	if _, err := integrations.RequireKind(atmosConfig.Auth.Integrations, integrationName, integrations.KindAzureAKS); err != nil {
		return err
	}

	// Execute the integration (handles authentication, AKS describe, kubeconfig write).
	// The CLI overrides are no-ops when empty, so the integration's configured values win.
	ctx := context.Background()
	return mgr.ExecuteIntegration(ctx, integrationName,
		types.WithKubeconfigPath(kubeconfigPath),
		types.WithAlias(alias))
}

// aksKubeconfigDirectParams bundles the parameters needed to authenticate,
// describe an AKS cluster, and write its kubeconfig via the direct
// (non-integration) path, used by executeAKSUpdateKubeconfigDirect.
type aksKubeconfigDirectParams struct {
	clusterName    string
	resourceGroup  string
	subscriptionID string
	kubeconfigPath string
	alias          string
	identityName   string
	// realm is the explicitly configured auth realm; a non-empty realm scopes
	// the kubeconfig user and default context names.
	realm string
	// legacyRealms are derived realms whose names unreleased builds wrote.
	legacyRealms []string
}

// executeAKSUpdateKubeconfigDirect runs AKS kubeconfig update using the Go SDK with explicit parameters.
func executeAKSUpdateKubeconfigDirect(p *aksKubeconfigDirectParams) error {
	defer perf.Track(nil, "aks.executeAKSUpdateKubeconfigDirect")()

	// Load atmos config.
	atmosConfig, err := initCliConfig(schema.ConfigAndStacksInfo{}, false)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitConfig, err)
	}

	// Create auth manager and authenticate.
	authStackInfo := &schema.ConfigAndStacksInfo{
		AuthContext: &schema.AuthContext{},
	}
	credStore := credentials.NewCredentialStoreWithConfig(&atmosConfig.Auth)
	validator := validation.NewValidator()

	mgr, err := newAuthManager(&atmosConfig.Auth, credStore, validator, authStackInfo, atmosConfig.CliConfigPath)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitializeAuthManager, err)
	}

	ctx := context.Background()
	whoami, err := mgr.Authenticate(ctx, p.identityName)
	if err != nil {
		return errUtils.WrapIdentityAuthFailed(p.identityName, err)
	}

	// mgr is an AuthManager interface; guard against a nil whoami (a (nil, nil) return) before
	// dereferencing Credentials, in addition to the by-design nil-credentials case.
	if whoami == nil || whoami.Credentials == nil {
		return fmt.Errorf("%w: no credentials available", errUtils.ErrIdentityAuthFailed)
	}

	if p.subscriptionID == "" {
		if azureCreds, ok := whoami.Credentials.(*types.AzureCredentials); ok {
			p.subscriptionID = azureCreds.SubscriptionID
		}
	}

	// Scope the kube names to an explicitly configured auth realm, as the
	// azure/aks integration does; a derived realm keeps the names unchanged.
	p.realm, p.legacyRealms = kube.NameRealm(mgr.GetRealm().Value, realm.IsExplicit(mgr.GetRealm(), atmosConfig.Auth.RealmSource))

	return writeAKSKubeconfigDirect(ctx, whoami.Credentials, p)
}

// writeAKSKubeconfigDirect describes the AKS cluster and writes its kubeconfig
// entry, extracted from executeAKSUpdateKubeconfigDirect to keep it within
// the function-length limit.
func writeAKSKubeconfigDirect(ctx context.Context, creds types.ICredentials, p *aksKubeconfigDirectParams) error {
	// Create AKS client and describe cluster.
	client, err := newAKSClient(ctx, creds, p.subscriptionID)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrAKSIntegrationFailed, err)
	}

	info, err := describeCluster(ctx, client, p.subscriptionID, p.resourceGroup, p.clusterName)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrAKSIntegrationFailed, err)
	}

	// Write kubeconfig.
	kubeMgr, err := kube.NewKubeconfigManager(p.kubeconfigPath, "")
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrAKSIntegrationFailed, err)
	}

	clusterInfo := azureCloud.BuildKubeClusterInfo(info, p.identityName)
	clusterInfo.Realm = p.realm
	clusterInfo.LegacyRealms = p.legacyRealms
	if _, err := kubeMgr.WriteClusterConfig(clusterInfo, p.alias, "merge"); err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrAKSIntegrationFailed, err)
	}

	// The display name is the context name written: the alias, else [<realm>/]<resource ID>.
	displayName := kube.ContextName(info.ID, p.alias, p.realm)
	ui.Success(fmt.Sprintf("AKS kubeconfig: %s → %s", displayName, kubeMgr.GetPath()))

	return nil
}
