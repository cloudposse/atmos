package proexec

import (
	"sort"

	"github.com/cloudposse/atmos/pkg/component/output"
	io "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	// outputsDataVersion is the version of the `outputs` extension of the execution record (FR-010a).
	// It changes on its own, apart from the other extensions.
	outputsDataVersion = 1

	// outputsDataKey is the key of the extension in the record's data.
	outputsDataKey = "outputs"
)

// maskedOutputValue replaces the value of an output that its source marks sensitive. It is the
// placeholder that the rest of Atmos uses for a masked value.
const maskedOutputValue = io.MaskReplacement

// OutputsData builds the `outputs` extension from the lookups of one command, or nil when the command
// read no output. Each read carries the values of one source, or the error text when the read failed
// (FR-010). Sensitive values are replaced and every string passes the secret masker.
func OutputsData(reads []output.Read) map[string]any {
	defer perf.Track(nil, "proexec.OutputsData")()

	if len(reads) == 0 {
		return nil
	}
	entries := make([]any, 0, len(reads))
	for i := range reads {
		entries = append(entries, outputsEntry(&reads[i]))
	}
	return map[string]any{
		"version": outputsDataVersion,
		"reads":   entries,
	}
}

func outputsEntry(read *output.Read) map[string]any {
	entry := map[string]any{
		"component": read.Component,
		"stack":     read.Stack,
	}
	if read.Type != "" {
		entry["type"] = read.Type
	}
	if read.Err != "" {
		// A failed read has no values (FR-010). It never stops the upload.
		entry["error"] = io.MaskString(read.Err)
		return entry
	}

	keys := make([]string, 0, len(read.Values))
	for key := range read.Values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	values := make(map[string]any, len(keys))
	for _, key := range keys {
		value := read.Values[key]
		if value.Empty {
			continue
		}
		if value.Sensitive {
			values[key] = maskedOutputValue
			continue
		}
		values[key] = maskOutputValue(value.Value)
	}
	entry["values"] = values
	return entry
}

// maskOutputValue passes every string inside a value through the secret masker.
func maskOutputValue(value any) any {
	switch typed := value.(type) {
	case string:
		return io.MaskString(typed)
	case []string:
		masked := make([]any, len(typed))
		for i, item := range typed {
			masked[i] = io.MaskString(item)
		}
		return masked
	case []any:
		masked := make([]any, len(typed))
		for i, item := range typed {
			masked[i] = maskOutputValue(item)
		}
		return masked
	case map[string]any:
		masked := make(map[string]any, len(typed))
		for key, item := range typed {
			masked[key] = maskOutputValue(item)
		}
		return masked
	default:
		return value
	}
}

// withOutputs adds the `outputs` extension to the record data. Data that is not a map cannot carry an
// extension and is returned as it is, so the record of a command is never lost for this.
func withOutputs(data any, reads []output.Read) any {
	extension := OutputsData(reads)
	if extension == nil {
		return data
	}
	switch typed := data.(type) {
	case nil:
		return map[string]any{outputsDataKey: extension}
	case map[string]any:
		merged := make(map[string]any, len(typed)+1)
		for key, value := range typed {
			merged[key] = value
		}
		merged[outputsDataKey] = extension
		return merged
	default:
		return data
	}
}
