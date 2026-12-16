package dialect

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

func TestCompileLoad(t *testing.T) {
	t.Parallel()
	_, err := Compile(&syntax.FileOptions{}, "entry.star", `catalog = module.load("catalog.star")`, starlark.StringDict{"module": starlark.None})
	require.NoError(t, err)
}

func TestAutomationLoadAttributeLeavesTextUntouched(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		`output = "module.load('lib.star')"`,
		`output = 'module.load("lib.star")'`,
		`output = r"escaped\".load"`,
		`output = b"module.load('lib.star')"`,
		`output = """module.load("lib.star")
.load
"""`,
		`output = '''module.load('lib.star')
.load
'''`,
		`# module.load("lib.star")
output = "done"`,
		`obj.load_extra; obj.loader; obj.loadé; obj.Load`,
		`load("lib.star", "value")`,
		`def load(): pass`,
		`obj.if(True)`,
		`output = "unterminated .load`,
	} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			adapted, positions := loadAttributes(source)
			assert.Equal(t, source, adapted)
			assert.Empty(t, positions)
		})
	}
}

func TestAutomationLoadAttributePositions(t *testing.T) {
	t.Parallel()
	adapted, positions := loadAttributes("# .load\r\n\"é\"; module.load('a')\r\nmodule.load('b')")
	assert.Equal(t, "# .load\r\n\"é\"; module.Load('a')\r\nmodule.Load('b')", adapted)
	assert.Equal(t, map[[2]int32]bool{{2, 13}: true, {3, 8}: true}, positions)
}
