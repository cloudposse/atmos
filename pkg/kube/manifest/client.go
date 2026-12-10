package manifest

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"reflect"
	"strings"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/policy/recovery"
)

const (
	FieldManager = "atmos"
	// The metadataField const is the top-level Kubernetes object field that holds object metadata.
	metadataField = "metadata"
)

type Client struct {
	Recovery      *recovery.Runner
	dynamicClient dynamic.Interface
	mapper        meta.RESTMapper
	discovery     groupVersionDiscovery
	namespace     string
}

// groupVersionDiscovery is the uncached discovery lookup used to confirm that a kind is no longer served.
type groupVersionDiscovery interface {
	// GroupsAndMaybeResources, unlike ServerGroups, also reports the group versions whose discovery failed.
	GroupsAndMaybeResources() (*metav1.APIGroupList, map[schema.GroupVersion]*metav1.APIResourceList, map[schema.GroupVersion]error, error)
	ServerResourcesForGroupVersion(groupVersion string) (*metav1.APIResourceList, error)
}

type Result struct {
	Action    string
	Resource  string
	Namespace string
	Name      string
	// Diff holds the unified diff (GitHub ```diff syntax) between the live and
	// desired object for plan/diff operations. Empty for no-change objects,
	// Secret objects (deliberately omitted), and operations that do not diff.
	Diff string
}

// NewClient uses an existing dynamic client and REST mapping.
func NewClient(c dynamic.Interface, mapper meta.RESTMapper, namespace string) *Client {
	defer perf.Track(nil, "manifest.NewClient")()
	return &Client{dynamicClient: c, mapper: mapper, namespace: namespace}
}

func NewDefaultClient() (*Client, error) {
	defer perf.Track(nil, "manifest.NewDefaultClient")()
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	overrides := &clientcmd.ConfigOverrides{}
	clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides)

	restConfig, err := clientConfig.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("%w: failed to load client config: %w", errUtils.ErrKubernetesClientInit, err)
	}

	namespace, _, err := clientConfig.Namespace()
	if err != nil || namespace == "" {
		namespace = "default"
	}

	return NewManifestClient(restConfig, namespace)
}

// NewManifestClient provides the Atmos manifest apply, diff and delete operations for a cluster.
func NewManifestClient(restConfig *rest.Config, namespace string) (*Client, error) {
	defer perf.Track(nil, "kubernetes.NewManifestClient")()
	dynamicClient, err := dynamic.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to create dynamic client: %w", errUtils.ErrKubernetesClientInit, err)
	}

	discoveryClient, err := discovery.NewDiscoveryClientForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to create discovery client: %w", errUtils.ErrKubernetesClientInit, err)
	}

	return &Client{
		dynamicClient: dynamicClient,
		mapper:        restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(discoveryClient)),
		discovery:     discoveryClient,
		namespace:     namespace,
	}, nil
}

func (c *Client) Apply(ctx context.Context, objects []*unstructured.Unstructured) ([]Result, error) {
	defer perf.Track(nil, "kubernetes.Client.Apply")()

	results := make([]Result, 0, len(objects))
	for _, obj := range objects {
		resource, namespace, err := c.resourceFor(ctx, obj)
		if err != nil {
			return nil, err
		}

		data, err := json.Marshal(obj.Object)
		if err != nil {
			return nil, fmt.Errorf("%w: %s/%s for server-side apply: %w", errUtils.ErrKubernetesMarshal, obj.GetKind(), obj.GetName(), err)
		}

		force := true
		_, err = recovery.Call(ctx, c.Recovery, "patch", func() (*unstructured.Unstructured, error) {
			return resource.Patch(ctx, obj.GetName(), types.ApplyPatchType, data, metav1.PatchOptions{
				FieldManager: FieldManager,
				Force:        &force,
			})
		})
		if err != nil {
			return nil, fmt.Errorf("%w: %s/%s: %w", errUtils.ErrKubernetesApply, obj.GetKind(), obj.GetName(), err)
		}

		results = append(results, Result{
			Action:    "applied",
			Resource:  ResourceID(obj),
			Namespace: namespace,
			Name:      obj.GetName(),
		})
	}
	return results, nil
}

func (c *Client) Delete(ctx context.Context, objects []*unstructured.Unstructured) ([]Result, error) {
	defer perf.Track(nil, "kubernetes.Client.Delete")()

	results := make([]Result, 0, len(objects))
	for _, obj := range objects {
		resource, namespace, err := c.resourceFor(ctx, obj)
		if err != nil {
			// A kind the cluster no longer serves (e.g. its CRD was removed) has no objects left to delete.
			if meta.IsNoMatchError(err) && c.kindUnserved(ctx, obj.GroupVersionKind()) {
				results = append(results, Result{
					Action:    "not-found",
					Resource:  ResourceID(obj),
					Namespace: obj.GetNamespace(),
					Name:      obj.GetName(),
				})
				continue
			}
			return nil, err
		}

		// Use a distinct variable name so the not-found check below inspects the
		// delete result, not the (already nil-checked) error from resourceFor.
		deleteErr := recovery.Do(ctx, c.Recovery, "delete", func() error { return resource.Delete(ctx, obj.GetName(), metav1.DeleteOptions{}) })
		if deleteErr != nil && !errors.IsNotFound(deleteErr) {
			return nil, fmt.Errorf("%w: %s/%s: %w", errUtils.ErrKubernetesDelete, obj.GetKind(), obj.GetName(), deleteErr)
		}

		action := "deleted"
		if deleteErr != nil && errors.IsNotFound(deleteErr) {
			action = "not-found"
		}
		results = append(results, Result{
			Action:    action,
			Resource:  ResourceID(obj),
			Namespace: namespace,
			Name:      obj.GetName(),
		})
	}
	return results, nil
}

func (c *Client) Diff(ctx context.Context, objects []*unstructured.Unstructured) ([]Result, error) {
	defer perf.Track(nil, "kubernetes.Client.Diff")()

	results := make([]Result, 0, len(objects))
	for _, obj := range objects {
		resource, namespace, err := c.resourceFor(ctx, obj)
		if err != nil {
			return nil, err
		}

		data, err := json.Marshal(obj.Object)
		if err != nil {
			return nil, fmt.Errorf("%w: %s/%s for server dry-run: %w", errUtils.ErrKubernetesMarshal, obj.GetKind(), obj.GetName(), err)
		}

		force := true
		dryRunObject, err := recovery.Call(ctx, c.Recovery, "patch", func() (*unstructured.Unstructured, error) {
			return resource.Patch(ctx, obj.GetName(), types.ApplyPatchType, data, metav1.PatchOptions{
				FieldManager: FieldManager,
				Force:        &force,
				DryRun:       []string{metav1.DryRunAll},
			})
		})
		if err != nil {
			return nil, fmt.Errorf("%w: server dry-run apply %s/%s: %w", errUtils.ErrKubernetesDiff, obj.GetKind(), obj.GetName(), err)
		}

		liveObject, err := recovery.Call(ctx, c.Recovery, "get", func() (*unstructured.Unstructured, error) {
			return resource.Get(ctx, obj.GetName(), metav1.GetOptions{})
		})
		action := "changed"
		switch {
		case errors.IsNotFound(err):
			action = "create"
		case err != nil:
			return nil, fmt.Errorf("%w: read live %s/%s: %w", errUtils.ErrKubernetesDiff, obj.GetKind(), obj.GetName(), err)
		case objectsEqualForDiff(liveObject, dryRunObject):
			action = "no-change"
		}

		objResult := Result{
			Action:    action,
			Resource:  ResourceID(obj),
			Namespace: namespace,
			Name:      obj.GetName(),
		}
		// Capture the unified diff for changed/created objects. Secrets are
		// omitted so their data never reaches the unmasked CI job summary, and
		// no-change objects have nothing to show. On create, liveObject is nil
		// (NotFound), yielding an all-additions diff.
		if action != "no-change" && !isSecret(obj) {
			objResult.Diff = buildUnifiedDiff(liveObject, dryRunObject)
		}
		results = append(results, objResult)
	}
	return results, nil
}

// Validate performs a server-side dry-run apply for each object and aggregates
// per-object failures (rather than stopping at the first) so every invalid
// manifest is reported in a single run. Objects the server accepts are returned
// with a "valid" action.
func (c *Client) Validate(ctx context.Context, objects []*unstructured.Unstructured) ([]Result, error) {
	defer perf.Track(nil, "kubernetes.Client.Validate")()

	results := make([]Result, 0, len(objects))
	var errs []error
	for _, obj := range objects {
		resource, namespace, err := c.resourceFor(ctx, obj)
		if err != nil {
			errs = append(errs, err)
			continue
		}

		data, err := json.Marshal(obj.Object)
		if err != nil {
			errs = append(errs, fmt.Errorf("%w: %s/%s for server dry-run: %w", errUtils.ErrKubernetesMarshal, obj.GetKind(), obj.GetName(), err))
			continue
		}

		force := true
		_, err = recovery.Call(ctx, c.Recovery, "patch", func() (*unstructured.Unstructured, error) {
			return resource.Patch(ctx, obj.GetName(), types.ApplyPatchType, data, metav1.PatchOptions{
				FieldManager: FieldManager,
				Force:        &force,
				DryRun:       []string{metav1.DryRunAll},
			})
		})
		if err != nil {
			if guard.IsPolicyError(err) || ctx.Err() != nil {
				return results, err
			}
			errs = append(errs, fmt.Errorf("%w: %s/%s: %w", errUtils.ErrKubernetesValidate, obj.GetKind(), obj.GetName(), err))
			continue
		}

		results = append(results, Result{
			Action:    "valid",
			Resource:  ResourceID(obj),
			Namespace: namespace,
			Name:      obj.GetName(),
		})
	}

	return results, stderrors.Join(errs...)
}

// kindUnserved confirms a RESTMapper "no match" against discovery for every served version of the group,
// because objects of a removed version may still exist through another one.
// The mapper also reports no match for groups whose discovery failed (such as an
// unavailable aggregated API), where objects may still exist.
// Aggregated discovery omits stale versions from the group list, so any failed version of the group is inconclusive.
func (c *Client) kindUnserved(ctx context.Context, gvk schema.GroupVersionKind) bool {
	if c.discovery == nil {
		return false
	}

	type discoveredGroups struct {
		groups *metav1.APIGroupList
		failed map[schema.GroupVersion]error
	}
	discovered, err := recovery.Call(ctx, c.Recovery, "discovery", func() (discoveredGroups, error) {
		groups, _, failed, err := c.discovery.GroupsAndMaybeResources()
		return discoveredGroups{groups: groups, failed: failed}, err
	})
	if err != nil {
		return false
	}
	for groupVersion := range discovered.failed {
		if groupVersion.Group == gvk.Group {
			return false
		}
	}
	for _, version := range versionsForKind(discovered.groups, gvk) {
		groupVersion := schema.GroupVersion{Group: gvk.Group, Version: version}.String()
		if !c.versionLacksKind(ctx, groupVersion, gvk.Kind) {
			return false
		}
	}
	return true
}

func versionsForKind(groups *metav1.APIGroupList, gvk schema.GroupVersionKind) []string {
	versions := []string{gvk.Version}
	for i := range groups.Groups {
		if groups.Groups[i].Name != gvk.Group {
			continue
		}
		for _, served := range groups.Groups[i].Versions {
			if served.Version != gvk.Version {
				versions = append(versions, served.Version)
			}
		}
	}

	return versions
}

// versionLacksKind reports whether discovery positively confirms that the group version does not serve the kind.
func (c *Client) versionLacksKind(ctx context.Context, groupVersion, kind string) bool {
	list, err := recovery.Call(ctx, c.Recovery, "discovery", func() (*metav1.APIResourceList, error) {
		return c.discovery.ServerResourcesForGroupVersion(groupVersion)
	})
	if err != nil {
		return errors.IsNotFound(err)
	}

	for i := range list.APIResources {
		if strings.EqualFold(list.APIResources[i].Kind, kind) {
			return false
		}
	}
	return true
}

func (c *Client) resourceFor(ctx context.Context, obj *unstructured.Unstructured) (dynamic.ResourceInterface, string, error) {
	if obj.GetName() == "" {
		return nil, "", fmt.Errorf("%w: %s", errUtils.ErrKubernetesMissingMetadataName, ResourceID(obj))
	}

	gvk := obj.GroupVersionKind()
	if gvk.Empty() {
		return nil, "", fmt.Errorf("%w: %s", errUtils.ErrKubernetesMissingGVK, obj.GetName())
	}

	mapping, err := recovery.Call(ctx, c.Recovery, "RESTMapping", func() (*meta.RESTMapping, error) {
		return c.mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	})
	if err != nil {
		return nil, "", fmt.Errorf("%w: GVK %s: %w", errUtils.ErrKubernetesResolveResource, gvk.String(), err)
	}

	namespaceableResource := c.dynamicClient.Resource(mapping.Resource)
	resource := dynamic.ResourceInterface(namespaceableResource)
	namespace := ""
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
		namespace = obj.GetNamespace()
		if namespace == "" {
			namespace = c.namespace
			obj.SetNamespace(namespace)
		}
		resource = namespaceableResource.Namespace(namespace)
	}

	return resource, namespace, nil
}

func objectsEqualForDiff(live *unstructured.Unstructured, dryRun *unstructured.Unstructured) bool {
	liveCopy := live.DeepCopy()
	dryRunCopy := dryRun.DeepCopy()
	normalizeForDiff(liveCopy)
	normalizeForDiff(dryRunCopy)
	return reflect.DeepEqual(liveCopy.Object, dryRunCopy.Object)
}

func normalizeForDiff(obj *unstructured.Unstructured) {
	unstructured.RemoveNestedField(obj.Object, metadataField, "creationTimestamp")
	unstructured.RemoveNestedField(obj.Object, metadataField, "generation")
	unstructured.RemoveNestedField(obj.Object, metadataField, "managedFields")
	unstructured.RemoveNestedField(obj.Object, metadataField, "resourceVersion")
	unstructured.RemoveNestedField(obj.Object, metadataField, "uid")
	unstructured.RemoveNestedField(obj.Object, "status")
}

func ResourceID(obj *unstructured.Unstructured) string {
	defer perf.Track(nil, "manifest.ResourceID")()
	gvk := obj.GroupVersionKind()
	if gvk.Group == "" {
		return fmt.Sprintf("%s/%s", gvk.Version, gvk.Kind)
	}
	return fmt.Sprintf("%s/%s/%s", gvk.Group, gvk.Version, gvk.Kind)
}
