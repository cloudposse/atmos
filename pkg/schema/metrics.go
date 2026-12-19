package schema

// MetricsSettings contains configuration for local command-execution metrics display.
type MetricsSettings struct {
	// Enabled shows local per-command and final resource summaries. Defaults to false. CI and Atmos Pro reporting are independent.
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" mapstructure:"enabled"`
}
