package policy

import (
	"net/netip"
	"strings"
	"testing"
	"text/template"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/template/render"
)

func TestStaticFuncs(t *testing.T) {
	original := template.FuncMap{
		"ds":            func(string) string { return "live" },
		"datasource":    func(string) string { return "live" },
		"include":       func(string) string { return "live" },
		"aws":           func() any { return nil },
		"ec2meta":       func(string) string { return "live" },
		"ec2region":     func() string { return "live" },
		"upper":         strings.ToUpper,
		"notInTheInput": nil,
	}
	delete(original, "notInTheInput")

	got := StaticFuncs(original)

	for _, name := range []string{"ds", "datasource", "include", "aws", "ec2meta", "ec2region"} {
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
		boom := errUtils.ErrInvalidFlag
		inner := func(template.FuncMap, *render.Data) (template.FuncMap, error) { return nil, boom }
		_, err := StaticWrapper(inner)(funcs, nil)
		require.ErrorIs(t, err, boom)
	})
}

func TestStaticNetNamespace(t *testing.T) {
	native := NewMockNativeNetFuncs(gomock.NewController(t))

	t.Run("plain constructor", func(t *testing.T) {
		got := staticNetNamespace(func() any { return native }).(func() any)()
		ns, ok := got.(*staticNetFuncs)
		require.True(t, ok)
		assert.Same(t, native, ns.nativeNetFuncs)
		_, err := ns.LookupIP("example.com")
		require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
		_, err = ns.LookupIPs("example.com")
		require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
		_, err = ns.LookupCNAME("example.com")
		require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
		_, err = ns.LookupSRV("example.com")
		require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
		_, err = ns.LookupSRVs("example.com")
		require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
		_, err = ns.LookupTXT("example.com")
		require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)

		// Pure helpers are promoted from the wrapped namespace; lookups never reach it.
		native.EXPECT().ParseAddr("10.0.0.1").Return(netip.MustParseAddr("10.0.0.1"), nil)
		addr, err := ns.ParseAddr("10.0.0.1")
		require.NoError(t, err)
		assert.Equal(t, "10.0.0.1", addr.String())
	})

	t.Run("policy-wrapped constructor", func(t *testing.T) {
		got, err := staticNetNamespace(func() (any, error) { return native, nil }).(func() (any, error))()
		require.NoError(t, err)
		assert.IsType(t, &staticNetFuncs{}, got)

		boom := errUtils.ErrInvalidFlag
		_, err = staticNetNamespace(func() (any, error) { return nil, boom }).(func() (any, error))()
		require.ErrorIs(t, err, boom)

		_, err = staticNetNamespace(func() (any, error) { return "not a namespace", nil }).(func() (any, error))()
		require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
	})

	t.Run("unknown shape is denied", func(t *testing.T) {
		_, err := staticNetNamespace("x").(func(...any) (any, error))()
		require.ErrorIs(t, err, errUtils.ErrLiveTemplateFunctionStatic)
	})
}

func TestIsLiveFunction(t *testing.T) {
	for _, name := range []string{"env", "file", "datasource", "datasourceExists", "getHostByName", "atmos", "tpl"} {
		assert.True(t, IsLiveFunction(name), name)
	}
	for _, name := range []string{"upper", "toJson", "index", ""} {
		assert.False(t, IsLiveFunction(name), name)
	}
}

func TestIsDatasourceRegistryFunction(t *testing.T) {
	assert.True(t, IsDatasourceRegistryFunction("datasourceExists"))
	assert.False(t, IsDatasourceRegistryFunction("datasource"))
}
