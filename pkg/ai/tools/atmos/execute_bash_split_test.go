package atmos

import (
	"testing"

	"github.com/stretchr/testify/assert"

	errUtils "github.com/cloudposse/atmos/errors"
)

// These tests only parse and check commands; nothing is executed. The assertRefused and
// assertAllowed helpers are in execute_bash_forms_test.go.

func TestValidateShellCommand_FindOperandsMustBeOneArgument(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandNotLiteral,
		"X='a -o -delete'; find tree -name $X",
		"find . -fprintf $F '%p'",
		"find . -fprintf out.txt $FMT",
		"find . -name {x,-delete}",
		"find . -name *.tf",
	)
	assertAllowed(t, `find . -name "$X"`, "find . -name '*.tf'", `find . -fprintf out.txt "$FMT"`)
}

func TestValidateShellCommand_FindExecPlaceholder(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandFromInput,
		`find tree -type f -exec sh -c 'echo {}' \;`,
		`find . -exec {} \;`,
		`find . -exec env -u {} ls \;`,
		`find . -execdir bash -c 'cat {}' \;`,
	)
	assertAllowed(t,
		`find tree -type f -exec sh -c 'echo hello' \;`,
		`find . -exec grep x {} \;`,
		`find . -exec sh -c 'echo "$1"' sh {} \;`,
		"find . -exec wc -l {} +",
	)
}

func TestValidateShellCommand_FindExecArgumentsMustBeOneArgument(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandNotLiteral,
		"X='; -delete'; find tree -type f -exec echo {} $X",
		`find . -exec grep $P {} \;`,
		`find . -exec echo "$@" \;`,
	)
	assertAllowed(t, `find . -exec grep "$P" {} \;`)
}

func TestValidateShellCommand_AliasesThatTakeLaterWords(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandAliasUnsupported,
		"alias x=env\nx rm victim",
		"alias x='sh -c'",
		"alias x='nice '",
		"alias x='ls;'",
		"alias x='ls &'",
		"alias x=time",
		"alias x='true && sudo'",
		"alias x=find",
		"alias x=xargs",
	)
	assertRefused(t, errUtils.ErrAICommandNotLiteral, "alias {x=rm,y}")
	assertAllowed(t, "alias ll='ls -la'", "alias gs='git status'")
}

func TestValidateShellCommand_EnvAssignmentOperands(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandBlacklisted,
		"env =x rm victim",
		"env -- -a=1 rm victim",
		"env -- FOO=1 rm victim",
		"sudo =x rm victim",
	)
	assertAllowed(t, "env --unset=HOME ls", "env --split-string='FOO=1 ls'", "env -- FOO=1 ls")
}

func TestValidateShellCommand_XargsPlaceholderInWrapperWords(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandFromInput,
		"printf S | xargs -I u env -u 'rm victim' echo",
		"ls | xargs -I{} env -u {} ls",
		"ls | xargs -I@ nice -n @ ls",
		"ls | xargs -I{} timeout {} ls",
		"ls | xargs -I{} bash -o {} -c 'echo ok'",
	)
	assertAllowed(t, "ls | xargs -I{} grep -l x {}", "find . -print0 | xargs -0 -I{} wc -l {}")
}

func TestValidateShellCommand_SkippedValuesMustBeOneArgument(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandNotLiteral,
		"X='HOME rm'; env -u $X victim",
		"X='errexit -c'; bash -o $X 'rm victim'",
		"bash --rcfile $RC -c ls",
		"timeout -s $SIG 5 ls",
		"env -u HOME* ls",
		"eval echo *",
	)
	assertAllowed(t,
		`env -u "$X" ls`,
		`bash -o "$OPT" -c 'echo ok'`,
		`timeout -s "$SIG" 5 ls`,
		"env -u HOME ls",
	)
}

func TestValidateShellCommand_AliasesWithoutExecutable(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandAliasUnsupported,
		"alias x='A=B'\nx rm victim",
		"alias x='>out'\nx rm victim",
		"alias x='ls; A=B'",
	)
	assertAllowed(t, "alias ll='ls -la'", "alias x='A=B ls'")
}

func TestValidateShellCommand_NestedBraceListsInCommandName(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandNotLiteral, "r{m,{m}} victim", "{r{m},x} victim")
	assertAllowed(t, "find . -type f -exec grep -l x {} \\;", "echo {}")
}

func TestHasBracePattern(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]bool{
		"{a,b}": true, "x{1..3}": true, "r{m,{m}}": true, "{x{a,b}}": true,
		"{}": false, "{m}": false, "a}b{": false, `\{a,b}`: false, "plain": false,
	} {
		assert.Equal(t, want, hasBracePattern(raw), raw)
	}
}

func TestValidateShellCommand_BraceListAcrossQuotedParts(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandNotLiteral, `r{m,"m"} victim`, `r{m,'m'} victim`, `env r{m,"m"} victim`)
	assertAllowed(t, `echo '{a,b}'`, `echo "{a,b}"`, `ls "{x}"`)
}

func TestValidateShellCommand_GlobAcrossQuotedParts(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandNotLiteral, `env r["m"] victim`, `env r['m'] victim`, `find . -delet["e"]`)
	// As a command name, r["m"] does not parse as bash (it reads as an array element).
	assertRefused(t, errUtils.ErrAICommandParseFailed, `r["m"] victim`)
	assertAllowed(t, `echo "[x]"`, `echo '*'`, `ls "a[1]"`)
}

func TestValidateShellCommand_EscapedPatternCharactersStayLiteral(t *testing.T) {
	t.Parallel()

	assertAllowed(t, `find . -name {a\,b"c"}`, `find . -name a\*b`, `echo \{a,b\}`)
}
