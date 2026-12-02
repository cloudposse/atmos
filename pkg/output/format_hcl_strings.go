package output

import (
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// hclKeywordKeys are object keys that are valid identifiers but that HCL's expression parser treats specially at the
// start of an object constructor or as literal values (`{ for ... }` starts a for expression), so they are always
// quoted. Quoting them is harmless: a quoted key is always read as a literal string.
var hclKeywordKeys = map[string]bool{
	"for":   true,
	"in":    true,
	"if":    true,
	"null":  true,
	"true":  true,
	"false": true,
}

// quoteHCLString returns s as an HCL quoted string literal. It escapes using HCL's own rules rather than Go's: quotes,
// backslashes and control characters are escaped, and the template introducers `${` and `%{` are written as `$${` and
// `%%{`, so the value is never interpreted as an interpolation or directive when the file is loaded.
func quoteHCLString(s string) string {
	return string(hclwrite.TokensForValue(cty.StringVal(s)).Bytes())
}

// hclObjectKey returns key as written in an HCL object constructor. Keys that are valid HCL identifiers (and not
// keywords) are written bare, preserving the existing output. Any other key, such as one with spaces or slashes, a
// leading digit, an empty string or a keyword, is written as a quoted string so the generated file parses and keeps
// the key exactly.
func hclObjectKey(key string) string {
	if hclsyntax.ValidIdentifier(key) && !hclKeywordKeys[key] {
		return key
	}
	return quoteHCLString(key)
}
