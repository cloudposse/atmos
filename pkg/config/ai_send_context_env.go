package config

import (
	"os"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

// aiSendContextEnv is the environment variable that overrides ai.send_context.
const aiSendContextEnv = "ATMOS_AI_SEND_CONTEXT"

// setAISendContextEnv applies ATMOS_AI_SEND_CONTEXT to ai.send_context. Before the setting became
// part of the shared configuration, the AI commands read the variable themselves and accepted
// "yes" as well as "true" and "1"; any other value meant off. The value is normalized here, so a
// shell that still exports a legacy value cannot make configuration decoding fail for every command.
// LoadConfig calls it after profiles are loaded, so the variable overrides profile settings too.
func setAISendContextEnv(v *viper.Viper) {
	raw, ok := os.LookupEnv(aiSendContextEnv)
	if !ok || raw == "" {
		return
	}
	v.Set("ai.send_context", parseAISendContext(raw))
}

// parseAISendContext converts an ATMOS_AI_SEND_CONTEXT value to a boolean. It accepts the values
// strconv.ParseBool accepts and, ignoring case, yes/no and on/off. An unrecognized value means off,
// so a typo never sends stack context.
func parseAISendContext(raw string) bool {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "yes", "on":
		return true
	case "no", "off":
		return false
	}
	enabled, err := strconv.ParseBool(value)
	return err == nil && enabled
}
