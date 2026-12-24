package tools

import (
	iolib "github.com/cloudposse/atmos/pkg/io"
)

// maskedError reports a masked message while keeping the original error in the chain,
// so errors.Is and errors.As still see the sentinel it wraps.
type maskedError struct {
	msg string
	err error
}

func (m *maskedError) Error() string { return m.msg }
func (m *maskedError) Unwrap() error { return m.err }

// maskError returns err with registered secrets and known secret patterns masked in its text.
// An error whose text has nothing to mask is returned unchanged.
func maskError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	masked := iolib.MaskString(msg)
	if masked == msg {
		return err
	}
	return &maskedError{msg: masked, err: err}
}

// maskValue masks every string inside a structured value, including nested maps and slices.
// Maps and slices are copied, so the tool's own data is not modified.
func maskValue(value interface{}) interface{} {
	switch v := value.(type) {
	case string:
		return iolib.MaskString(v)
	case map[string]interface{}:
		return maskData(v)
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = maskValue(item)
		}
		return out
	case []map[string]interface{}:
		out := make([]map[string]interface{}, len(v))
		for i, item := range v {
			out[i] = maskData(item)
		}
		return out
	case []string:
		out := make([]string, len(v))
		for i, item := range v {
			out[i] = iolib.MaskString(item)
		}
		return out
	default:
		return value
	}
}

// maskData returns a copy of data with every string value masked.
func maskData(data map[string]interface{}) map[string]interface{} {
	if data == nil {
		return nil
	}
	out := make(map[string]interface{}, len(data))
	for key, value := range data {
		out[key] = maskValue(value)
	}
	return out
}

// maskResult masks everything in a result that is sent outward: output, error text, and data.
func maskResult(result *Result) {
	if result == nil {
		return
	}
	result.Output = iolib.MaskString(result.Output)
	result.Error = maskError(result.Error)
	result.Data = maskData(result.Data)
}
