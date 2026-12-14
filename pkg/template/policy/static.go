package policy

import (
	"net"
	"text/template"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/template/render"
)

// liveFunctionNames are the Gomplate functions and namespaces that read data outside the
// stack configuration: datasources (files, HTTP, cloud stores), provider namespaces and DNS.
var liveFunctionNames = []string{
	"datasource",
	"ds",
	"include",
	"datasourceReachable",
	"defineDatasource",
	"aws",
	"gcp",
	"getHostByName",
}

// StaticFuncs returns a copy of funcs in which every function that reads live data fails
// with ErrLiveTemplateFunctionStatic, leaving local interpolation untouched.
func StaticFuncs(funcs template.FuncMap) template.FuncMap {
	defer perf.Track(nil, "policy.StaticFuncs")()

	result := make(template.FuncMap, len(funcs))
	for name, fn := range funcs {
		result[name] = fn
	}
	for _, name := range liveFunctionNames {
		if _, ok := result[name]; !ok {
			continue
		}
		result[name] = staticDenied(name)
	}
	if fn, ok := result["net"]; ok {
		result["net"] = staticNetNamespace(fn)
	}
	return result
}

// staticNetFuncs keeps the pure IP helpers of the net namespace and fails its DNS lookups.
// The embedded namespace promotes every method that is not shadowed here.
type staticNetFuncs struct {
	nativeNetFuncs
}

func staticNetDenied(function string) error {
	return liveDenied("net." + function)
}

func (staticNetFuncs) LookupIP(any) (string, error) { return "", staticNetDenied("LookupIP") }

func (staticNetFuncs) LookupIPs(any) ([]string, error) { return nil, staticNetDenied("LookupIPs") }

func (staticNetFuncs) LookupCNAME(any) (string, error) { return "", staticNetDenied("LookupCNAME") }

func (staticNetFuncs) LookupSRV(any) (*net.SRV, error) { return nil, staticNetDenied("LookupSRV") }

func (staticNetFuncs) LookupSRVs(any) ([]*net.SRV, error) { return nil, staticNetDenied("LookupSRVs") }

func (staticNetFuncs) LookupTXT(any) ([]string, error) { return nil, staticNetDenied("LookupTXT") }

// staticNetNamespace wraps the net namespace constructor, whether or not policy admission
// already wrapped it. A constructor of an unknown shape is denied outright.
func staticNetNamespace(fn any) any {
	switch constructor := fn.(type) {
	case func() any:
		if native, ok := constructor().(nativeNetFuncs); ok {
			return func() any { return &staticNetFuncs{nativeNetFuncs: native} }
		}
	case func() (any, error):
		return func() (any, error) {
			value, err := constructor()
			if err != nil {
				return nil, err
			}
			native, ok := value.(nativeNetFuncs)
			if !ok {
				return nil, liveDenied("net")
			}
			return &staticNetFuncs{nativeNetFuncs: native}, nil
		}
	}
	return staticDenied("net")
}

// staticDenied returns a variadic function usable both as a function and as a namespace
// constructor that fails when called.
func staticDenied(name string) func(...any) (any, error) {
	return func(...any) (any, error) {
		return nil, liveDenied(name)
	}
}

func liveDenied(name string) error {
	return errUtils.Build(errUtils.ErrLiveTemplateFunctionStatic).
		WithContext("function", name).
		WithHint("Use only values from the stack configuration, such as .vars, in this template, or run without --dry-run.").
		Err()
}

// StaticWrapper applies StaticFuncs after inner, so it replaces the final guarded functions.
// A nil inner leaves the assembled map as is before restricting it.
func StaticWrapper(inner render.FuncsWrapper) render.FuncsWrapper {
	defer perf.Track(nil, "policy.StaticWrapper")()

	return func(funcs template.FuncMap, sources *render.Data) (template.FuncMap, error) {
		if inner != nil {
			var err error
			if funcs, err = inner(funcs, sources); err != nil {
				return nil, err
			}
		}
		return StaticFuncs(funcs), nil
	}
}
