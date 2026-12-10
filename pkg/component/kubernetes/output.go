package kubernetes

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/component/output/sourceauth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Output keys of a Kubernetes component (FR-002).
const (
	OutputKeyNamespace = "namespace"
	OutputKeyResources = "resources"
)

// objectLoader loads the objects that the component declares.
type objectLoader func(req *output.Request) ([]*unstructured.Unstructured, error)

// clusterProbe asks the live cluster which of the objects do not exist. It also returns the namespace
// that the namespaced objects live in.
type clusterProbe func(ctx context.Context, objects []*unstructured.Unstructured) (namespace string, missing []string, err error)

// outputReader reads the outputs of a Kubernetes component from its cluster (FR-007).
type outputReader struct {
	load  objectLoader
	probe clusterProbe
}

// NewOutputReader returns the Kubernetes output reader with the given loader and cluster probe.
func NewOutputReader(load objectLoader, probe clusterProbe) output.Reader {
	return &outputReader{load: load, probe: probe}
}

func init() {
	output.Register(cfg.KubernetesComponentType, NewOutputReader(loadDeclaredObjects, probeCluster))
}

// loadDeclaredObjects loads the inline manifests and the manifest paths of the component. It never
// provisions or generates files, because a read must not change anything.
func loadDeclaredObjects(req *output.Request) ([]*unstructured.Unstructured, error) {
	final, _ := req.Section[cfg.ComponentSectionName].(string)
	if final == "" {
		final = req.Ref.Component
	}
	componentPath, err := u.GetComponentPath(req.AtmosConfig, cfg.KubernetesComponentType, "", final)
	if err != nil {
		return nil, fmt.Errorf("%w: component path: %w", errUtils.ErrPathResolution, err)
	}
	provider := resolveProvider(req.AtmosConfig, req.Section)
	return manifestLoader{componentPath: componentPath, provider: provider}.Load(req.Section)
}

// probeCluster checks every object against the cluster that the Kubernetes configuration selects.
func probeCluster(ctx context.Context, objects []*unstructured.Unstructured) (string, []string, error) {
	client, err := newSDKClient()
	if err != nil {
		return "", nil, err
	}
	return client.Missing(ctx, objects)
}

// Missing reads each object from the cluster without changing it. It returns the objects that are
// not found and the namespace of the namespaced objects. Any failure other than "not found" is an error.
func (c *sdkClient) Missing(ctx context.Context, objects []*unstructured.Unstructured) (string, []string, error) {
	defer perf.Track(nil, "kubernetes.sdkClient.Missing")()

	namespace := c.namespace
	var missing []string
	for _, obj := range objects {
		resource, objectNamespace, err := c.resourceFor(ctx, obj)
		if err != nil {
			return "", nil, err
		}
		if objectNamespace != "" {
			namespace = objectNamespace
		}
		if _, err := resource.Get(ctx, obj.GetName(), metav1.GetOptions{}); err != nil {
			if errors.IsNotFound(err) {
				missing = append(missing, resourceName(obj))
				continue
			}
			return "", nil, fmt.Errorf("read %s: %w", resourceName(obj), err)
		}
	}
	return namespace, missing, nil
}

// resourceName is the `Kind/name` form of an object.
func resourceName(obj *unstructured.Unstructured) string {
	return obj.GetKind() + "/" + obj.GetName()
}

// Contract returns the keys of a Kubernetes component. Both identify what the cluster holds.
func (r *outputReader) Contract() output.Contract {
	return output.Contract{
		Type:        cfg.KubernetesComponentType,
		Identifying: []string{OutputKeyNamespace, OutputKeyResources},
	}
}

// Read confirms in the cluster that every declared object exists. A missing object is reported as
// ErrOutputNotFound, so a read before the first apply fails and names it.
func (r *outputReader) Read(ctx context.Context, req *output.Request) (output.Set, error) {
	defer perf.Track(req.AtmosConfig, "kubernetes.outputReader.Read")()

	objects, err := r.load(req)
	if err != nil {
		return output.Set{}, err
	}
	if len(objects) == 0 {
		return output.Set{}, fmt.Errorf("%w: component %q in stack %q declares no Kubernetes objects",
			errUtils.ErrOutputNotFound, req.Ref.Component, req.Ref.Stack)
	}

	// The cluster is reached with the identity of the source component (FR-007d).
	var (
		namespace string
		missing   []string
	)
	err = sourceauth.Run(ctx, req, func() error {
		var probeErr error
		namespace, missing, probeErr = r.probe(ctx, objects)
		return probeErr
	})
	if err != nil {
		return output.Set{}, fmt.Errorf("read the cluster for component %q in stack %q: %w", req.Ref.Component, req.Ref.Stack, err)
	}
	if len(missing) > 0 {
		return output.Set{}, fmt.Errorf("%w: the cluster has no %v (component %q in stack %q)",
			errUtils.ErrOutputNotFound, missing, req.Ref.Component, req.Ref.Stack)
	}

	names := make([]string, 0, len(objects))
	for _, obj := range objects {
		names = append(names, resourceName(obj))
	}
	return output.Set{
		Component: req.Ref.Component,
		Stack:     req.Ref.Stack,
		Type:      cfg.KubernetesComponentType,
		Values: map[string]output.Value{
			OutputKeyNamespace: {Value: namespace, Kind: output.KeyIdentifying},
			OutputKeyResources: {Value: names, Kind: output.KeyIdentifying},
		},
		ReadAt: time.Now(),
	}, nil
}
