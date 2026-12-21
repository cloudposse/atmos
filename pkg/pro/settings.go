package pro

// UploadStatusBlockEnabledBehavior is the edition transition after which a component's
// `settings.pro` block enables `--upload-status` unless it sets `enabled: false`, matching how the
// instance inventory reads the same block. Earlier editions upload only with an explicit
// `settings.pro.enabled: true`.
const UploadStatusBlockEnabledBehavior = "pro.upload_status.block_enabled"

// settingsEnabledKey is the `enabled` key of a `settings.pro` block.
const settingsEnabledKey = "enabled"

// BlockEnabled reports whether a present `settings.pro` block enables Atmos Pro. A block is
// enabled by default: only an explicit boolean `enabled: false` disables it, and a missing or
// non-boolean value (for example the string "true") keeps the default. The caller is
// responsible for confirming the block exists.
func BlockEnabled(block map[string]any) bool {
	if enabled, ok := block[settingsEnabledKey].(bool); ok {
		return enabled
	}
	return true
}
