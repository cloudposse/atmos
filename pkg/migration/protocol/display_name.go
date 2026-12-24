package protocol

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxProjectDisplayNameRunes = 255

// ValidProjectDisplayName accepts printable project labels without treating them as API paths.
//
//nolint:lintroller // Keep display-name validation usable by protocol-only plugin consumers.
func ValidProjectDisplayName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.RuneCountInString(name) <= maxProjectDisplayNameRunes &&
		strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) || r == utf8.RuneError }) < 0
}
