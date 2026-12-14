package policy

import (
	"errors"
	"strings"
	"testing"
	"text/template"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/template/render"
)

func TestStaticFuncs(t *testing.T) {
	original := template.FuncMap{
		"ds":            func(string) string { return "live" },
		"datasource":    func(string) string { return "live" },
		"include":       func(string) string { return "live" },
		"aws":           func() any { return nil },
		"upper":         strings.ToUpper,
		"notInTheInput": nil,
	}
	delete(original, "notInTheInput")

	got := StaticFuncs(original)

	for _, name := range []string{"ds", "datasource", "include", "aws"} {
		fn, ok := got[name].(func(...any) (any, error))
		require.True(t, ok, name)
		_, err := fn("alias")
		require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic, name)
	}
	assert.NotContains(t, got, "gcp", "functions absent from the input are not added")
	assert.Equal(t, "A", got["upper"].(func(string) string)("a"), "local functions are untouched")
	// The input map is not modified.
	assert.Equal(t, "live", original["ds"].(func(string) string)("x"))
}

func TestStaticWrapper(t *testing.T) {
	funcs := template.FuncMap{"ds": func(string) string { return "live" }}

	t.Run("applies after the inner wrapper", func(t *testing.T) {
		called := false
		inner := func(f template.FuncMap, _ *render.Data) (template.FuncMap, error) {
			called = true
			return f, nil
		}
		got, err := StaticWrapper(inner)(funcs, nil)
		require.NoError(t, err)
		assert.True(t, called)
		_, denied := got["ds"].(func(...any) (any, error))
		assert.True(t, denied)
	})

	t.Run("nil inner still restricts", func(t *testing.T) {
		got, err := StaticWrapper(nil)(funcs, nil)
		require.NoError(t, err)
		_, denied := got["ds"].(func(...any) (any, error))
		assert.True(t, denied)
	})

	t.Run("inner failure is returned", func(t *testing.T) {
		boom := errors.New("boom")
		inner := func(template.FuncMap, *render.Data) (template.FuncMap, error) { return nil, boom }
		_, err := StaticWrapper(inner)(funcs, nil)
		require.ErrorIs(t, err, boom)
	})
}
