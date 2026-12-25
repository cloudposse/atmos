package policy

import (
	"net"
	"slices"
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
	// Top-level aliases of the aws namespace, installed independently of it; they call IMDS.
	"ec2meta",
	"ec2dynamic",
	"ec2tag",
	"ec2tags",
	"ec2region",
}

// manifestFunctionNames are the other functions and namespaces that depend on where a template runs:
// they read the environment, use the datasources registered so far, evaluate another template, or
// have methods that policy admission checks one by one.
var manifestFunctionNames = []string{
	"datasourceExists",
	"listDatasources",
	"env",
	"getenv",
	"expandenv",
	"file",
	netNamespace,
	"data",
	"tmpl",
	"tpl",
	"atmos",
}

// IsLiveFunction reports whether a function, or any method of a namespace, reads or changes something
// outside the stack configuration, or gives a different result or policy decision when it does not run
// in the manifest that calls it.
func IsLiveFunction(name string) bool {
	defer perf.Track(nil, "policy.IsLiveFunction")()

	return slices.Contains(liveFunctionNames, name) || slices.Contains(manifestFunctionNames, name)
}

// IsDatasourceRegistryFunction reports whether a function defines or inspects the datasources of the
// render that calls it.
func IsDatasourceRegistryFunction(name string) bool {
	defer perf.Track(nil, "policy.IsDatasourceRegistryFunction")()

	switch name {
	case "defineDatasource", "datasourceExists", "datasourceReachable", "listDatasources":
		return true
	default:
		return false
	}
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
	if fn, ok := result[netNamespace]; ok {
		result[netNamespace] = staticNetNamespace(fn)
	}
	return result
}

// staticNetFuncs keeps the pure IP helpers of the net namespace and fails its DNS lookups.
// The embedded namespace promotes every method that is not shadowed here.
type staticNetFuncs struct {
	nativeNetFuncs
}

// netNamespace is the gomplate namespace whose DNS lookups static rendering blocks.
const netNamespace = "net"

// staticNetDenied returns the static-rendering error for a net namespace function.
func staticNetDenied(function string) error {
	return liveDenied(netNamespace + "." + function)
}

// LookupIP rejects the DNS lookup in static rendering.
func (staticNetFuncs) LookupIP(any) (string, error) {
	defer perf.Track(nil, "policy.staticNetFuncs.LookupIP")()

	return "", staticNetDenied("LookupIP")
}

// LookupIPs rejects the DNS lookup in static rendering.
func (staticNetFuncs) LookupIPs(any) ([]string, error) {
	defer perf.Track(nil, "policy.staticNetFuncs.LookupIPs")()

	return nil, staticNetDenied("LookupIPs")
}

// LookupCNAME rejects the DNS lookup in static rendering.
func (staticNetFuncs) LookupCNAME(any) (string, error) {
	defer perf.Track(nil, "policy.staticNetFuncs.LookupCNAME")()

	return "", staticNetDenied("LookupCNAME")
}

// LookupSRV rejects the DNS lookup in static rendering.
func (staticNetFuncs) LookupSRV(any) (*net.SRV, error) {
	defer perf.Track(nil, "policy.staticNetFuncs.LookupSRV")()

	return nil, staticNetDenied("LookupSRV")
}

// LookupSRVs rejects the DNS lookup in static rendering.
func (staticNetFuncs) LookupSRVs(any) ([]*net.SRV, error) {
	defer perf.Track(nil, "policy.staticNetFuncs.LookupSRVs")()

	return nil, staticNetDenied("LookupSRVs")
}

// LookupTXT rejects the DNS lookup in static rendering.
func (staticNetFuncs) LookupTXT(any) ([]string, error) {
	defer perf.Track(nil, "policy.staticNetFuncs.LookupTXT")()

	return nil, staticNetDenied("LookupTXT")
}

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
				return nil, liveDenied(netNamespace)
			}
			return &staticNetFuncs{nativeNetFuncs: native}, nil
		}
	}
	return staticDenied(netNamespace)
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
