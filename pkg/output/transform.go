package output

import (
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// TransformOutputKeys applies the key transformations selected in opts to outputs and returns the result. It flattens
// first (when opts.Flatten is set) and then uppercases (when opts.Uppercase is set). Both transformations can map two
// different outputs to the same name, for example `port` and `PORT` with --uppercase, or `db = { host = ... }` and
// `db_host` with --flatten. Writing both into one map would silently keep only one of the values, so a collision is
// reported as ErrOutputKeyCollision naming both outputs, before anything is formatted or written.
func TransformOutputKeys(outputs map[string]any, opts FormatOptions) (map[string]any, error) {
	defer perf.Track(nil, "output.TransformOutputKeys")()

	// Apply transformations in order: flatten first, then uppercase.
	transformed := outputs
	var origins map[string]string
	if opts.Flatten {
		f := newFlattener(opts.GetFlattenSeparator())
		f.flattenMap(outputs, "", "")
		if f.err != nil {
			return nil, f.err
		}
		transformed, origins = f.result, f.origins
	}
	if !opts.Uppercase {
		return transformed, nil
	}
	return uppercaseKeys(transformed, origins)
}

// uppercaseKeys returns outputs with every key uppercased. The origins map gives the output path each key came from
// (set when the keys were flattened); keys missing from it are reported as themselves. Keys are visited in sorted order so
// the reported collision is deterministic.
func uppercaseKeys(outputs map[string]any, origins map[string]string) (map[string]any, error) {
	origin := func(key string) string {
		if o, ok := origins[key]; ok {
			return o
		}
		return key
	}

	transformed := make(map[string]any, len(outputs))
	seen := make(map[string]string, len(outputs))
	for _, k := range sortedKeys(outputs) {
		upper := strings.ToUpper(k)
		if previous, ok := seen[upper]; ok {
			return nil, keyCollisionError("--uppercase", origin(previous), origin(k), upper)
		}
		seen[upper] = k
		transformed[upper] = outputs[k]
	}
	return transformed, nil
}

// keyCollisionError reports that a key transformation mapped outputs first and second to the same name.
func keyCollisionError(transform, first, second, name string) error {
	return errUtils.Build(fmt.Errorf("%w: %q and %q both become %q", errUtils.ErrOutputKeyCollision, first, second, name)).
		WithExplanationf("%s maps the outputs %q and %q to the same name %q, so one of the values would be lost.",
			transform, first, second, name).
		WithHintf("Rename one of the outputs so the names stay distinct after %s.", transform).
		WithHintf("Run without %s, or use --format=json or --format=yaml without it, to export the outputs unchanged.", transform).
		WithContext("first", first).
		WithContext("second", second).
		WithContext("name", name).
		Err()
}

// FlattenMap recursively flattens nested maps and arrays into a single-level map with compound keys.
// For example: {"config": {"host": "localhost", "port": 3000}} becomes
// {"config_host": "localhost", "config_port": 3000} with separator "_".
// Arrays are flattened with numeric indices: {"hosts": ["a", "b"]} becomes
// {"hosts_0": "a", "hosts_1": "b"}.
// When two entries flatten to the same key, the first one in sorted key order is kept. Use TransformOutputKeys to
// report such collisions as an error instead.
func FlattenMap(m map[string]any, prefix, separator string) map[string]any {
	defer perf.Track(nil, "output.FlattenMap")()

	f := newFlattener(separator)
	f.flattenMap(m, prefix, prefix)
	return f.result
}

// flattener builds a flattened map and remembers which output path produced each flattened key, so a collision can
// name both outputs.
type flattener struct {
	separator string
	result    map[string]any
	// origins maps each flattened key to a readable path of the value it came from, such as `db.host` or `hosts[0]`.
	origins map[string]string
	// err is the first collision found; flattening continues so FlattenMap still returns a complete map.
	err error
}

func newFlattener(separator string) *flattener {
	return &flattener{separator: separator, result: map[string]any{}, origins: map[string]string{}}
}

// flattenMap flattens m under key (the flattened name so far) and path (the readable path so far). Keys are visited
// in sorted order so the kept value and the reported collision do not depend on map iteration order.
func (f *flattener) flattenMap(m map[string]any, key, path string) {
	for _, k := range sortedKeys(m) {
		childKey, childPath := k, k
		if key != "" {
			childKey = key + f.separator + k
		}
		if path != "" {
			childPath = path + "." + k
		}
		f.flattenValue(m[k], childKey, childPath)
	}
}

// flattenSlice flattens an array with numeric indices.
// For example: {"hosts": ["a", "b"]} becomes {"hosts_0": "a", "hosts_1": "b"}.
func (f *flattener) flattenSlice(slice []any, key, path string) {
	for i, v := range slice {
		f.flattenValue(v, fmt.Sprintf("%s%s%d", key, f.separator, i), fmt.Sprintf("%s[%d]", path, i))
	}
}

// flattenValue flattens a single value into the result map.
func (f *flattener) flattenValue(v any, key, path string) {
	switch val := v.(type) {
	case map[string]any:
		// Recursively flatten nested maps.
		f.flattenMap(val, key, path)
	case []any:
		// Flatten arrays with numeric indices.
		f.flattenSlice(val, key, path)
	default:
		// Scalar values are stored as-is, unless an earlier value already produced the same key.
		if previous, ok := f.origins[key]; ok {
			if f.err == nil {
				f.err = keyCollisionError("--flatten", previous, path, key)
			}
			return
		}
		f.origins[key] = path
		f.result[key] = v
	}
}
