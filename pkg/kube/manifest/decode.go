package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// yamlDecodeBufferSize is the buffer size used by the YAML/JSON stream decoder.
const yamlDecodeBufferSize = 4096

// Decode reads a multi-document Kubernetes YAML or JSON stream.
func Decode(data []byte) ([]*unstructured.Unstructured, error) {
	defer perf.Track(nil, "kubernetes.DecodeManifest")()
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), yamlDecodeBufferSize)
	objects := make([]*unstructured.Unstructured, 0)

	for {
		var raw map[string]any
		if err := decoder.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("failed to decode Kubernetes manifest: %w", err)
		}
		if len(raw) == 0 {
			continue
		}

		obj := &unstructured.Unstructured{Object: raw}
		if obj.GetAPIVersion() == "" || obj.GetKind() == "" {
			return nil, errUtils.ErrManifestMissingAPIVersionKind
		}

		if obj.IsList() {
			if err := obj.EachListItem(func(item runtime.Object) error {
				itemObj, ok := item.(*unstructured.Unstructured)
				if !ok {
					return errUtils.ErrManifestListItemNotObject
				}
				objects = append(objects, itemObj)
				return nil
			}); err != nil {
				return nil, err
			}
			continue
		}

		objects = append(objects, obj)
	}

	return objects, nil
}
