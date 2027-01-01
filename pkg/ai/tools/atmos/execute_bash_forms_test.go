package atmos

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// These tests only parse and check commands; nothing is executed.

// assertRefused checks that each command is refused with the given error.
func assertRefused(t *testing.T, want error, commands ...string) {
	t.Helper()
	for _, command := range commands {
		t.Run("refused "+command, func(t *testing.T) {
			t.Parallel()
			require.ErrorIs(t, validateShellCommand(command), want, "command: %q", command)
		})
	}
}

// assertAllowed checks that each command passes the check.
func assertAllowed(t *testing.T, commands ...string) {
	t.Helper()
	for _, command := range commands {
		t.Run("allowed "+command, func(t *testing.T) {
			t.Parallel()
			assert.NoError(t, validateShellCommand(command), "command: %q", command)
		})
	}
}

func TestValidateShellCommand_ShellLoneDashEndsOptions(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandShellStdin, "echo 'rm x' | sh -", "echo 'rm x' | bash -e -")
	assertRefused(t, errUtils.ErrAICommandBlacklisted, "sh -c - 'rm x'", "bash -ec - 'echo ok; rm x'")
	assertAllowed(t, "sh -c - 'echo ok'")
}

func TestValidateShellCommand_FindArgumentsMustBeWrittenOut(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandNotLiteral,
		"A=-delete; find . $A",
		`find "$DIR" -name x`,
		"find . -{delete,print}",
		"find . {-delete,-print}",
		"find . -*",
	)
	assertAllowed(t,
		`find . -name "$X"`,
		"find stacks/* -name x",
		"find . -name '*.tf'",
		`find . -newer "$REF" -print`,
	)
}

func TestValidateShellCommand_FindExecWithRunTimeWord(t *testing.T) {
	t.Parallel()

	// A run-time word inside -exec can be the ";" that ends it.
	assertRefused(t, errUtils.ErrAICommandBlacklisted,
		`END=';'; find . -type f -exec echo {} "$END" -delete`,
		`find . -exec echo {} "$END" -exec rm {} \;`,
	)
	assertRefused(t, errUtils.ErrAICommandNotLiteral, `find . -exec echo "$A" "$B" \;`)
	assertAllowed(t, `find . -exec grep "$P" {} \;`, `find . -exec grep -l "$P" {} +`)
}

func TestValidateShellCommand_TimeOptions(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandBlacklisted,
		"time -o out rm x",
		"time -f '%e' rm x",
		"time -p rm x",
		"time --output=out rm x",
	)
	assertAllowed(t, "time -o out ls", "time ls -la")
}

func TestValidateShellCommand_AssignmentWordsThatSplit(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandNotLiteral,
		"X='a rm'; env FOO=$X victim",
		"sudo FOO=$X victim",
		`env FOO="$@" victim`,
		`env FOO="${a[@]}" victim`,
		"env FOO=$(echo a rm) victim",
		"env {FOO=a,rm} victim",
	)
	assertAllowed(t, `env FOO="$X" ls`, `env FOO="$(git rev-parse HEAD)" ls`)
}

func TestValidateShellCommand_EnvDashIsOption(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandBlacklisted, "env - rm victim", "env - FOO=1 rm victim")
	assertAllowed(t, "env - ls")
}

func TestValidateShellCommand_XargsInputCannotSupplyCommand(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandFromInput,
		"printf 'rm victim' | xargs -0 sh -c",
		"echo rm victim | xargs env",
		"echo rm victim | xargs nice",
		"echo rm victim | xargs timeout 5",
		"echo rm victim | xargs nice -n",
		"echo 'rm victim' | xargs env -S",
		"echo -delete | xargs find .",
		"echo 'rm victim' | xargs -I{} sh -c '{}'",
		"echo rm | xargs -I @ @ victim",
		"echo 'rm victim' | xargs -i sh -c 'echo {}; {}'",
		"echo 'rm victim' | xargs --replace=@ sh -c @",
		"echo rm | xargs xargs",
	)
	assertRefused(t, errUtils.ErrAICommandShellStdin, "echo victim | xargs sh")
	assertAllowed(t,
		"ls | xargs sh -c 'echo ok'",
		"find . -type f | xargs grep -l vpc",
		"find . -type f -print0 | xargs -0 -I{} wc -l {}",
		`ls | xargs -I{} sh -c 'echo "$1"' sh {}`,
		"echo ls | xargs command -v",
		"ls | xargs",
	)
}

func TestValidateShellCommand_EnvSplitStringMustBePlain(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandSplitStringNotPlain,
		"env -S '#' rm victim",
		`env -S 'rm\_victim'`,
		`env -S '"rm" x'`,
		`env -S 'echo ${HOME}'`,
		"env -S 'a;b'",
	)
	assertAllowed(t, "env -S 'FOO=1 git status'", "env -S '-i git status'")
}

func TestValidateShellCommand_GroupedShortOptions(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandBlacklisted,
		"echo victim | xargs -rn 1 rm",
		"echo victim | xargs -n1 rm",
		"env -iu HOME /bin/rm victim",
		"timeout -vs KILL 5 rm victim",
		"env -iS 'rm victim'",
		"sudo -nu root rm x",
		"nice -10 rm x",
	)
	assertRefused(t, errUtils.ErrAICommandUnknownOption, "nice -x 5 rm x", "command -px rm x")
	assertAllowed(t, "ls | xargs -rn 1 grep x", "nice -n10 ls", "timeout -vs KILL 5 ls")
}

func TestValidateShellCommand_LongOptionAbbreviations(t *testing.T) {
	t.Parallel()

	assertRefused(t, errUtils.ErrAICommandBlacklisted,
		"env --split 'rm x'",
		"env --split='rm x'",
		"env --uns HOME rm x",
		"env --uns=HOME rm x",
		"timeout --sig KILL 5 rm x",
	)
	// Unknown and ambiguous (--ignore-environment or --ignore-signal) long options.
	assertRefused(t, errUtils.ErrAICommandUnknownOption, "env --bogus rm x", "env --ignore rm x")
	assertAllowed(t, "env --unset HOME ls", "timeout --signal=KILL 5 ls", "env --version")
}

func TestValidateShellCommand_ScriptMustPassBothShellGrammars(t *testing.T) {
	t.Parallel()

	// POSIX shells such as dash read these differently from bash.
	assertRefused(t, errUtils.ErrAICommandParseFailed, "echo &>/dev/null rm victim", "sh -c 'echo &>/dev/null rm victim'")
	assertRefused(t, errUtils.ErrAICommandBlacklisted, "((rm -f - victim))", "sh -c '((rm -f - victim))'")
	assertAllowed(t, "[ -f atmos.yaml ] && echo found", "echo $((1 + 2))")
}
