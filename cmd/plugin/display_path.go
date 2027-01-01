package plugin

import "github.com/cloudposse/atmos/pkg/plugin/config"

// displayPath renders filesystem paths relative to the working directory when possible.
func displayPath(path string) string { return config.DisplayPath(path) }
