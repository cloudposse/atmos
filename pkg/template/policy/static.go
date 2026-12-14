package policy

import (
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
	return result
}

// staticDenied returns a variadic function usable both as a function and as a namespace
// constructor that fails when called.
func staticDenied(name string) func(...any) (any, error) {
	return func(...any) (any, error) {
		return nil, errUtils.Build(errUtils.ErrLiveTemplateFunctionStatic).
			WithContext("function", name).
			WithHint("Use only values from the stack configuration, such as .vars, in this template, or run without --dry-run.").
			Err()
	}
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
