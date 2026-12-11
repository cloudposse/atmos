package kubernetes

import (
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	runtimeschema "k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/cloudposse/atmos/pkg/kube/manifest"
)

func prependApplyDryRunReactor(fakeClient *fake.FakeDynamicClient, returned *unstructured.Unstructured) {
	fakeClient.PrependReactor("patch", "*", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, returned, nil
	})
}

func newFakeSDKClient(objects ...runtime.Object) *sdkClient {
	client, _ := newFakeSDKClientWithFake(objects...)
	return client
}

// newFakeSDKClientWithFake returns the sdkClient together with the underlying
// fake dynamic client so tests can install reactors (e.g. to make a server-side
// apply dry-run succeed, which the fake otherwise rejects).
func newFakeSDKClientWithFake(objects ...runtime.Object) (*sdkClient, *fake.FakeDynamicClient) {
	mapper := meta.NewDefaultRESTMapper([]runtimeschema.GroupVersion{{Version: "v1"}})
	mapper.Add(
		runtimeschema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"},
		meta.RESTScopeNamespace,
	)
	mapper.Add(
		runtimeschema.GroupVersionKind{Version: "v1", Kind: "Namespace"},
		meta.RESTScopeRoot,
	)
	mapper.Add(
		runtimeschema.GroupVersionKind{Version: "v1", Kind: "Secret"},
		meta.RESTScopeNamespace,
	)

	dynamicClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)
	return manifest.NewClient(dynamicClient, mapper, "default"), dynamicClient
}

func kubernetesObject(apiVersion, kind, name, namespace string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": apiVersion,
		"kind":       kind,
		"metadata": map[string]any{
			"name": name,
		},
	}}
	if namespace != "" {
		obj.SetNamespace(namespace)
	}
	return obj
}
