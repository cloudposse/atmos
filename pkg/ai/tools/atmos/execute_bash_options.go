package atmos

import (
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
)

// The optionKind type says how a wrapper option reads its value.
type optionKind int

const (
	// The optFlag kind takes no value.
	optFlag optionKind = iota + 1
	// The optValue kind takes a value: the rest of the word, or else the next word.
	optValue
	// The optOptional kind takes a value only when it is attached (-ifoo, --eof=foo).
	optOptional
	// The optScript kind takes a command line as its value (env -S).
	optScript
	// The optNoRun kind makes the wrapper look the command up instead of running it.
	optNoRun
	// The optPlaceholder kind takes the string that xargs replaces with input (-I).
	optPlaceholder
	// The optOptionalPlaceholder kind is optPlaceholder with an optional attached value (-i).
	optOptionalPlaceholder
)

// The defaultPlaceholder string is what xargs -i and --replace replace without a value.
const defaultPlaceholder = "{}"

// parsedOption is one option of a wrapper command line.
type parsedOption struct {
	kind     optionKind
	value    string // The attached value (-n1, --unset=HOME).
	attached bool   // The value was attached to the option word.
}

// shortOptions builds the table of single-letter options from letters grouped by kind.
func shortOptions(groups map[optionKind]string) map[byte]optionKind {
	table := make(map[byte]optionKind)
	for kind, letters := range groups {
		for i := range len(letters) {
			table[letters[i]] = kind
		}
	}
	return table
}

// longOptions builds the table of long options (without "--") from names grouped by kind.
// Every wrapper also accepts --help and --version.
func longOptions(groups map[optionKind][]string) map[string]optionKind {
	table := map[string]optionKind{"help": optFlag, "version": optFlag}
	for kind, names := range groups {
		for _, name := range names {
			table[name] = kind
		}
	}
	return table
}

// parseWrapperOption reads one option word (starting with "-") of a wrapper. Each letter
// of a group of short options is read in turn, and a letter that takes a value takes the
// rest of the word. A long option may be abbreviated to any unambiguous prefix. An option
// the wrapper does not have is refused, because it is unknown whether it takes a value.
func parseWrapperOption(spec *wrapperSpec, word string) (parsedOption, error) {
	if strings.HasPrefix(word, endOfOptions) {
		return parseLongOption(spec, word)
	}
	for j := 1; j < len(word); j++ {
		kind, ok := spec.short[word[j]]
		if !ok {
			return parsedOption{}, fmt.Errorf("%w: %s", errUtils.ErrAICommandUnknownOption, word)
		}
		if kind == optFlag {
			continue
		}
		rest := word[j+1:]
		return parsedOption{kind: kind, value: rest, attached: rest != ""}, nil
	}
	return parsedOption{kind: optFlag}, nil
}

// parseLongOption reads a long option, with its value when it is attached with "=".
func parseLongOption(spec *wrapperSpec, word string) (parsedOption, error) {
	name, value, attached := strings.Cut(word[len(endOfOptions):], "=")
	kind, ok := matchLongOption(spec.long, name)
	if !ok {
		return parsedOption{}, fmt.Errorf("%w: %s", errUtils.ErrAICommandUnknownOption, word)
	}
	return parsedOption{kind: kind, value: value, attached: attached}, nil
}

// matchLongOption finds a long option by its full name or by an unambiguous prefix, as
// GNU getopt_long does.
func matchLongOption(table map[string]optionKind, name string) (optionKind, bool) {
	if kind, ok := table[name]; ok {
		return kind, true
	}
	if name == "" {
		return 0, false
	}
	var found optionKind
	matches := 0
	for option, kind := range table {
		if strings.HasPrefix(option, name) {
			found = kind
			matches++
		}
	}
	return found, matches == 1
}
