package operator

import (
	"embed"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	errUtils "github.com/cloudposse/atmos/errors"
	cluster "github.com/cloudposse/atmos/pkg/component/kubernetes"
	"github.com/cloudposse/atmos/pkg/version"
)

//go:embed config/crds.yaml config/controller.yaml
var manifests embed.FS

func installation(image, namespace string, uninstall bool) ([]*unstructured.Unstructured, error) {
	var result []*unstructured.Unstructured
	for _, file := range []string{"config/crds.yaml", "config/controller.yaml"} {
		if uninstall && file == "config/crds.yaml" {
			continue
		}
		raw, err := manifests.ReadFile(file)
		if err != nil {
			return nil, err
		}
		objs, err := cluster.DecodeManifest(raw)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if err := configureObject(o, image, namespace); err != nil {
				return nil, err
			}
		}
		result = append(result, objs...)
	}
	if uninstall {
		slices.Reverse(result)
	}
	return result, nil
}

func configureObject(o *unstructured.Unstructured, image, namespace string) error {
	switch o.GetKind() {
	case "RoleBinding":
		subjects, _, err := unstructured.NestedSlice(o.Object, "subjects")
		if err != nil {
			return err
		}
		for _, s := range subjects {
			s.(map[string]any)["namespace"] = namespace
		}
		if err := unstructured.SetNestedSlice(o.Object, subjects, "subjects"); err != nil {
			return err
		}
	case "Deployment":
		return configureDeployment(o, image)
	}
	return nil
}

func configureDeployment(o *unstructured.Unstructured, image string) error {
	if release := strings.TrimPrefix(version.Version, "v"); release != "" && release != "test" {
		labels := o.GetLabels()
		labels["app.kubernetes.io/version"] = strings.ReplaceAll(release, "+", "_")
		o.SetLabels(labels)
	}
	containers, _, err := unstructured.NestedSlice(o.Object, specField, "template", specField, "containers")
	if err != nil || len(containers) != 1 {
		return errUtils.ErrOperatorEmbeddedDeployment
	}
	c := containers[0].(map[string]any)
	c["image"] = image
	for _, v := range c["env"].([]any) {
		env := v.(map[string]any)
		if env["name"] == "ATMOS_OPERATOR_IMAGE" {
			env["value"] = image
		}
	}
	return unstructured.SetNestedSlice(o.Object, containers, specField, "template", specField, "containers")
}
