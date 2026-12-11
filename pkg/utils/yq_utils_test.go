package utils

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	logging "gopkg.in/op/go-logging.v1"
	yaml "gopkg.in/yaml.v3"

	atmosyq "github.com/cloudposse/atmos/internal/yq"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestEvaluateYqExpression_InvalidYAML tests the error case when yaml.Unmarshal fails.
func TestEvaluateYqExpression_InvalidYAML(t *testing.T) {
	// Create a test with invalid YAML that will cause yaml.Unmarshal to fail.
	// Create a test function that will try to unmarshal invalid YAML.
	var node yaml.Node
	err := yaml.Unmarshal([]byte("invalid: yaml: :"), &node)

	// Verify that we get an error from yaml.Unmarshal.
	assert.Error(t, err, "Invalid YAML should cause an error")
}

// TestEvaluateYqExpression_NilDataWithDefault verifies that YQ default
// values work when the input data is nil.
//
// Regression guard: Previously, nil was converted to "null\n" YAML which
// caused YQ to error when accessing a key with the fallback operator.
// Expected: `.missing // "default"` should return "default" when data is nil.
// This test ensures the fix continues to work correctly.
func TestEvaluateYqExpression_NilDataWithDefault(t *testing.T) {
	result, err := EvaluateYqExpression(nil, nil, `.missing // "default"`)

	// Verify that YQ correctly processes nil data with default values.
	require.NoError(t, err)
	assert.Equal(t, "default", result)
}

// TestEvaluateYqExpression_EmptyMapWithDefault verifies that YQ default
// values work when the input data is an empty map.
//
// This should work correctly - YQ can access missing keys on empty maps
// and the fallback operator should return the default value.
func TestEvaluateYqExpression_EmptyMapWithDefault(t *testing.T) {
	result, err := EvaluateYqExpression(nil, map[string]any{}, `.missing // "default"`)

	require.NoError(t, err)
	assert.Equal(t, "default", result)
}

// TestEvaluateYqExpression_NilDataWithListDefault verifies that YQ default
// values work with list fallback expressions when input is nil.
//
// Regression guard: Ensures nil input with list defaults works correctly.
func TestEvaluateYqExpression_NilDataWithListDefault(t *testing.T) {
	result, err := EvaluateYqExpression(nil, nil, `.items // ["a", "b", "c"]`)

	require.NoError(t, err)
	assert.Equal(t, []any{"a", "b", "c"}, result)
}

// TestEvaluateYqExpression_NilDataWithMapDefault verifies that YQ default
// values work with map fallback expressions when input is nil.
//
// Regression guard: Ensures nil input with map defaults works correctly.
func TestEvaluateYqExpression_NilDataWithMapDefault(t *testing.T) {
	result, err := EvaluateYqExpression(nil, nil, `.config // {"key": "value"}`)

	require.NoError(t, err)
	expected := map[string]any{"key": "value"}
	assert.Equal(t, expected, result)
}

// TestEvaluateYqExpression_EmptyMapNestedKeyWithDefault verifies that YQ default
// values work when accessing nested keys on empty maps.
func TestEvaluateYqExpression_EmptyMapNestedKeyWithDefault(t *testing.T) {
	result, err := EvaluateYqExpression(nil, map[string]any{}, `.parent.child // "default"`)

	require.NoError(t, err)
	assert.Equal(t, "default", result)
}

// TestEvaluateYqExpression_ExistingKeyNoDefault verifies that existing keys
// return their values even when a default is provided.
func TestEvaluateYqExpression_ExistingKeyNoDefault(t *testing.T) {
	data := map[string]any{
		"bucket": "my-bucket",
	}
	result, err := EvaluateYqExpression(nil, data, `.bucket // "default-bucket"`)

	require.NoError(t, err)
	assert.Equal(t, "my-bucket", result)
}

func TestEvaluateYqExpression_TemplateScalar(t *testing.T) {
	data := map[string]any{
		"stacks": map[string]any{
			"name_template": "{{ .vars.stage }}",
		},
	}

	result, err := EvaluateYqExpression(nil, data, ".stacks.name_template")

	require.NoError(t, err)
	assert.Equal(t, "{{ .vars.stage }}", result)
}

// TestEvaluateYqExpression_NullValueWithDefault verifies that YQ default
// values work when a key exists but has a null value.
//
// This tests the YQ semantics of null // "default".
func TestEvaluateYqExpression_NullValueWithDefault(t *testing.T) {
	data := map[string]any{
		"bucket": nil,
	}
	result, err := EvaluateYqExpression(nil, data, `.bucket // "default-bucket"`)

	require.NoError(t, err)
	// YQ's // operator returns the alternative when the value is null.
	assert.Equal(t, "default-bucket", result)
}

// TestEvaluateYqExpression_ARNWithTrailingColons tests that ARN strings ending
// with colons are correctly preserved as strings and not misinterpreted as maps.
// This is a regression test for issue #2031.
func TestEvaluateYqExpression_ARNWithTrailingColons(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	tests := []struct {
		name     string
		data     map[string]any
		yq       string
		expected string
	}{
		{
			name: "ARN ending with double colon",
			data: map[string]any{
				"secret_arn": "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::",
			},
			yq:       ".secret_arn",
			expected: "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::",
		},
		{
			name: "ARN ending with single colon",
			data: map[string]any{
				"secret_arn": "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret:",
			},
			yq:       ".secret_arn",
			expected: "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret:",
		},
		{
			name: "nested ARN with trailing colons",
			data: map[string]any{
				"secrets": map[string]any{
					"db_password": "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::",
					"db_username": "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:username::",
				},
			},
			yq:       ".secrets.db_password",
			expected: "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::",
		},
		{
			name: "simple value ending with colon",
			data: map[string]any{
				"value": "test:",
			},
			yq:       ".value",
			expected: "test:",
		},
		{
			name: "simple value ending with double colon",
			data: map[string]any{
				"value": "test::",
			},
			yq:       ".value",
			expected: "test::",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := EvaluateYqExpression(atmosConfig, tt.data, tt.yq)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestEvaluateYqExpression_MapSecretsScenario tests the exact scenario from issue #2031
// where !terraform.state returns AWS Secrets Manager ARNs that were being misinterpreted.
func TestEvaluateYqExpression_MapSecretsScenario(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	// This simulates what !terraform.state would return for a map of secrets.
	data := map[string]any{
		"map_secrets": map[string]any{
			"DB_PASSWORD": "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::",
			"DB_USERNAME": "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:username::",
		},
	}

	// Extract individual values.
	passwordResult, err := EvaluateYqExpression(atmosConfig, data, ".map_secrets.DB_PASSWORD")
	require.NoError(t, err)
	assert.Equal(t, "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::", passwordResult)

	usernameResult, err := EvaluateYqExpression(atmosConfig, data, ".map_secrets.DB_USERNAME")
	require.NoError(t, err)
	assert.Equal(t, "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:username::", usernameResult)

	// Extract the entire map - values should still be strings, not nested maps.
	mapResult, err := EvaluateYqExpression(atmosConfig, data, ".map_secrets")
	require.NoError(t, err)

	resultMap, ok := mapResult.(map[string]any)
	require.True(t, ok, "Result should be a map")

	// Verify DB_PASSWORD is a string, not a map.
	dbPassword, ok := resultMap["DB_PASSWORD"].(string)
	require.True(t, ok, "DB_PASSWORD should be a string, got %T", resultMap["DB_PASSWORD"])
	assert.Equal(t, "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:password::", dbPassword)

	// Verify DB_USERNAME is a string, not a map.
	dbUsername, ok := resultMap["DB_USERNAME"].(string)
	require.True(t, ok, "DB_USERNAME should be a string, got %T", resultMap["DB_USERNAME"])
	assert.Equal(t, "arn:aws:secretsmanager:us-east-2:123456789012:secret:my-secret-AbCdEf:username::", dbUsername)
}

// TestEvaluateYqExpressionWithType tests the generic EvaluateYqExpressionWithType function.
func TestEvaluateYqExpressionWithType(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	t.Run("extract map value", func(t *testing.T) {
		data := map[string]any{
			"name": "test-value",
		}
		result, err := EvaluateYqExpressionWithType(atmosConfig, data, ".")
		require.NoError(t, err)
		require.NotNil(t, result)
		// Result is a pointer to map[string]any.
		assert.Equal(t, "test-value", (*result)["name"])
	})

	t.Run("extract nested structure", func(t *testing.T) {
		data := map[string]any{
			"parent": map[string]any{
				"child": "nested-value",
			},
		}
		result, err := EvaluateYqExpressionWithType(atmosConfig, data, ".parent")
		require.NoError(t, err)
		require.NotNil(t, result)
	})

	t.Run("extract with default value", func(t *testing.T) {
		data := map[string]any{}
		result, err := EvaluateYqExpressionWithType(atmosConfig, data, `. // {"default": "value"}`)
		require.NoError(t, err)
		require.NotNil(t, result)
	})

	t.Run("invalid yq expression returns error", func(t *testing.T) {
		data := map[string]any{"key": "value"}
		_, err := EvaluateYqExpressionWithType(atmosConfig, data, ".[[[invalid")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to evaluate YQ expression")
	})

	t.Run("nil config works", func(t *testing.T) {
		data := map[string]any{"key": "value"}
		result, err := EvaluateYqExpressionWithType[map[string]any](nil, data, ".")
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, "value", (*result)["key"])
	})
}

// TestEvaluateYqExpression_ErrorPaths tests various error scenarios.
func TestEvaluateYqExpression_ErrorPaths(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	t.Run("invalid yq expression", func(t *testing.T) {
		data := map[string]any{"key": "value"}
		_, err := EvaluateYqExpression(atmosConfig, data, ".[[[invalid")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to evaluate YQ expression")
	})

	t.Run("complex valid expression", func(t *testing.T) {
		data := map[string]any{
			"items": []any{"a", "b", "c"},
		}
		result, err := EvaluateYqExpression(atmosConfig, data, ".items | length")
		require.NoError(t, err)
		// YQ returns length as integer.
		assert.Equal(t, 3, result)
	})

	t.Run("select expression", func(t *testing.T) {
		data := map[string]any{
			"items": []any{
				map[string]any{"name": "a", "value": 1},
				map[string]any{"name": "b", "value": 2},
			},
		}
		result, err := EvaluateYqExpression(atmosConfig, data, `.items[] | select(.name == "b") | .value`)
		require.NoError(t, err)
		assert.Equal(t, 2, result)
	})
}

// TestEvaluateYqExpression_ConcurrentCallsAreRaceFree covers #2821 and
// pins both of the process-global writes that used to happen on every
// call:
//
//   - configureYqLogger (now atmosyq.LoggerLevel + atmosyq.WithEvaluationLevel)
//     used to call logging.SetLevel directly on every call, so concurrent
//     stack file processing wrote go-logging's unsynchronized module level
//     map and died with "fatal error: concurrent map writes", or with the
//     read/write variant, because yq reads that same map from every
//     decoder.
//   - yqlib.InitExpressionParser lazily assigns yqlib.ExpressionParser
//     behind a plain nil check, so first evaluations wrote and read that
//     global at the same time. That one is a pointer write rather than a
//     map write, so the runtime does not catch it.
//
// Run under -race (make test-race) to see this fail without the fix.
func TestEvaluateYqExpression_ConcurrentCallsAreRaceFree(t *testing.T) {
	// Leave the level the rest of the package expects to find.
	defer atmosyq.SetLevel(atmosyq.SilentLevel)

	atmosConfig := &schema.AtmosConfiguration{Logs: schema.Logs{Level: "Info"}}
	require.Equal(t, atmosyq.SilentLevel, atmosyq.LoggerLevel(atmosConfig))

	const goroutines = 32
	data := map[string]any{"a": map[string]any{"b": "value"}}

	var wg sync.WaitGroup
	results := make(chan any, goroutines)
	errs := make(chan error, goroutines)

	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := EvaluateYqExpression(atmosConfig, data, ".a.b")
			if err != nil {
				errs <- err
				return
			}
			results <- result
		}()
	}
	wg.Wait()
	close(errs)
	close(results)

	for err := range errs {
		require.NoError(t, err)
	}
	require.Len(t, results, goroutines, "every goroutine must produce a result")
	for result := range results {
		assert.Equal(t, "value", result)
	}
	assert.Equal(t, atmosyq.SilentLevel, logging.GetLevel("yq-lib"),
		"concurrent evaluation must leave the configured level in place")
}

// TestEvaluateYqExpression_EdgeCases tests additional edge cases.
func TestEvaluateYqExpression_EdgeCases(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	t.Run("boolean values", func(t *testing.T) {
		data := map[string]any{"enabled": true}
		result, err := EvaluateYqExpression(atmosConfig, data, ".enabled")
		require.NoError(t, err)
		assert.Equal(t, true, result)
	})

	t.Run("numeric values", func(t *testing.T) {
		data := map[string]any{"count": 42}
		result, err := EvaluateYqExpression(atmosConfig, data, ".count")
		require.NoError(t, err)
		assert.Equal(t, 42, result)
	})

	t.Run("float values", func(t *testing.T) {
		data := map[string]any{"ratio": 3.14}
		result, err := EvaluateYqExpression(atmosConfig, data, ".ratio")
		require.NoError(t, err)
		assert.Equal(t, 3.14, result)
	})

	t.Run("array values", func(t *testing.T) {
		data := map[string]any{"items": []any{"a", "b", "c"}}
		result, err := EvaluateYqExpression(atmosConfig, data, ".items")
		require.NoError(t, err)
		resultArray, ok := result.([]any)
		require.True(t, ok)
		assert.Len(t, resultArray, 3)
	})

	t.Run("nested map values", func(t *testing.T) {
		data := map[string]any{
			"parent": map[string]any{
				"child": map[string]any{
					"grandchild": "value",
				},
			},
		}
		result, err := EvaluateYqExpression(atmosConfig, data, ".parent.child.grandchild")
		require.NoError(t, err)
		assert.Equal(t, "value", result)
	})

	t.Run("string with colons in middle", func(t *testing.T) {
		// String with colons in the middle (not at the end) should be preserved.
		data := map[string]any{"special": "key:value:data"}
		result, err := EvaluateYqExpression(atmosConfig, data, ".special")
		require.NoError(t, err)
		assert.Equal(t, "key:value:data", result)
	})

	t.Run("string starting with hash", func(t *testing.T) {
		data := map[string]any{"comment": "#this looks like a comment"}
		result, err := EvaluateYqExpression(atmosConfig, data, ".comment")
		require.NoError(t, err)
		assert.Equal(t, "#this looks like a comment", result)
	})
}

func TestEvaluateYqExpressionReturnsPublicUnevaluatedValues(t *testing.T) {
	region := yamlsource.Unevaluated{Tag: "!env", Arg: "AWS_REGION"}
	data := map[string]any{"backend": map[string]any{"region": region, "bucket": "state"}}

	for name, expression := range map[string]string{"whole document": ".", "sub-map": ".backend"} {
		t.Run(name, func(t *testing.T) {
			result, err := EvaluateYqExpression(nil, data, expression)
			require.NoError(t, err)

			found := yamlsource.FindUnevaluated(result)
			require.Len(t, found, 1, "the function stays a public Unevaluated value through yq")
			assert.Equal(t, region, found[0].Function)
			out, err := yaml.Marshal(result)
			require.NoError(t, err)
			assert.NotContains(t, string(out), "atmos-yaml-source", "the public result has no internal transport")
		})
	}
}
