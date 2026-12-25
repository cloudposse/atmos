// Package policy applies policy admission to the functions a Go template can
// call: every function and namespace is wrapped so a call is admitted against
// the template file it came from, and functions that read files, URLs or other
// sources confine those reads to what the policy allows.
package policy

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"text/template"

	"github.com/hairyhenderson/gomplate/v5/tmpl"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/template/render"
)

// Engine is the template engine name reported to policy admission.
const Engine = "go-template"

// SourceFileBinder is implemented by a template namespace (Atmos's `atmos`
// namespace) that performs its own admission checks: it returns a copy bound
// to the template file the calls come from, so those checks attribute each
// call to the right file.
type SourceFileBinder interface {
	BindSourceFile(file string) any
}

// TemplateFuncs wraps a private map, never the cached Sprig map.
// Namespace constructors are admission points too, including namespace values saved in template variables.
func TemplateFuncs(original template.FuncMap, file string, d *render.Data) (template.FuncMap, error) {
	defer perf.Track(nil, "policy.TemplateFuncs")()

	functionRules, err := guard.Enabled("function")
	if err != nil {
		return nil, err
	}
	sourceRules, err := guard.Enabled("source")
	if err != nil {
		return nil, err
	}
	if !functionRules && !sourceRules {
		return original, nil
	}
	result := make(template.FuncMap, len(original))
	for name, fn := range original {
		fn = policyNamespace(name, fn, file)
		if sourceRules {
			fn = policySourceFunction(name, fn, file, d)
		}
		result[name] = wrapTemplateFunction(name, fn, file)
	}

	return result, nil
}

// FuncsWrapper returns the template engine hook that applies policy admission to every
// function a template rendered from file can call, reading datasources through the render's own
// definitions.
func FuncsWrapper(file string) render.FuncsWrapper {
	defer perf.Track(nil, "policy.FuncsWrapper")()

	return func(funcs template.FuncMap, sources *render.Data) (template.FuncMap, error) {
		return TemplateFuncs(funcs, file, sources)
	}
}

// builtinFunctions are the text/template functions that neither Sprig nor Gomplate replaces. The engine
// does not wrap them, so no rule applies to them.
var builtinFunctions = []string{
	"and", "call", "eq", "ge", "gt", "html", "index", "js", "le", "len", "lt", "ne", "not", "or",
	"print", "printf", "println", "urlquery",
}

// methodNamespaces are the namespaces whose methods policyNamespace admits one by one.
var methodNamespaces = []string{"atmos", "data", "file", netNamespace, "tmpl"}

// addressFunctions are the functions and namespaces whose arguments the source rules check.
var addressFunctions = []string{
	"datasource", "ds", "include", "defineDatasource", "datasourceReachable", "getHostByName", "file", netNamespace,
}

// AdmitFunctions applies the function rules to calls made by file that will run later, in a render that
// no longer knows their source file. A call is a function name, or a namespace and its method as in
// "file.Read". It fails closed when a rule needs something only the running call knows: the method of a
// namespace held in a variable, or the address a source rule checks.
func AdmitFunctions(calls []string, file string) error {
	defer perf.Track(nil, "policy.AdmitFunctions")()

	functionRules, err := guard.Enabled("function")
	if err != nil {
		return err
	}
	sourceRules, err := guard.Enabled("source")
	if err != nil {
		return err
	}
	for _, call := range calls {
		if err := admitDeferredCall(call, file, functionRules, sourceRules); err != nil {
			return err
		}
	}
	return nil
}

// admitDeferredCall applies the function rules to one call that will run later, and refuses it when an
// enabled rule needs something only the running call knows.
func admitDeferredCall(call, file string, functionRules, sourceRules bool) error {
	name, _, hasMethod := strings.Cut(call, ".")
	if slices.Contains(builtinFunctions, name) {
		return nil
	}
	if (functionRules && !hasMethod && slices.Contains(methodNamespaces, name)) ||
		(sourceRules && slices.Contains(addressFunctions, name)) {
		return fmt.Errorf("%w: template function %q cannot be checked before it runs", errUtils.ErrPolicyInputUnavailable, call)
	}
	admissions := []string{name, call}
	if call == "env" {
		// Sprig's function, or Gomplate's namespace held in a variable: the rules for its methods apply too.
		admissions = append(admissions, "env.Getenv", "env.ExpandEnv")
	}
	for _, admitted := range slices.Compact(admissions) {
		if err := guard.Function(context.Background(), admitted, Engine, guard.FileOrigin(file)); err != nil {
			return err
		}
	}
	return nil
}

func wrapTemplateFunction(name string, fn any, file string) any {
	value := reflect.ValueOf(fn)
	typ := value.Type()
	errorType := reflect.TypeFor[error]()
	in := make([]reflect.Type, typ.NumIn())
	for i := range in {
		in[i] = typ.In(i)
	}
	out := make([]reflect.Type, typ.NumOut())
	for i := range out {
		out[i] = typ.Out(i)
	}
	hasError := len(out) == 2 && out[1] == errorType
	if !hasError {
		out = append(out, errorType)
	}
	wrapper := reflect.FuncOf(in, out, typ.IsVariadic())
	return reflect.MakeFunc(wrapper, func(args []reflect.Value) []reflect.Value {
		if err := admitTemplateCall(name, file, args); err != nil {
			return templateCallError(out, err)
		}
		var result []reflect.Value
		if typ.IsVariadic() {
			result = value.CallSlice(args)
		} else {
			result = value.Call(args)
		}
		if !hasError {
			result = append(result, reflect.Zero(errorType))
		}
		return result
	}).Interface()
}

func policyNamespace(name string, fn any, file string) any {
	switch name {
	case "atmos":
		if binder, ok := fn.(func() any)().(SourceFileBinder); ok {
			bound := binder.BindSourceFile(file)
			return func() any { return bound }
		}
	case "data":
		native := fn.(func() any)().(nativeDataFuncs)
		return func() any { return &policyDataFuncs{native: native, file: file} }
	case "file":
		native := fn.(func() interface{})().(nativeFileFuncs)
		return func() any { return &policyFileFuncs{native: native, file: file} }
	case "net":
		native, ok := fn.(func() interface{})().(nativeNetFuncs)
		if !ok {
			// The engine always installs the gomplate v3 compatibility shims; a net namespace
			// without them has methods no guard covers, so refuse it instead of exposing it.
			return func() (any, error) {
				return nil, fmt.Errorf("%w: net template namespace has no guarded collector", errUtils.ErrPolicyInputUnavailable)
			}
		}
		return func() any { return &policyNetFuncs{native: native, file: file} }
	case "tmpl":
		if constructor, ok := fn.(func() *tmpl.Template); ok {
			native := constructor()
			return func() any { return &policyTmplFuncs{native: native, file: file} }
		}
	case "env":
		if reflect.TypeOf(fn).NumIn() == 0 {
			native := fn.(func() interface{})().(nativeEnvFuncs)
			return func() any { return &policyEnvFuncs{native: native, file: file} }
		}
	}
	return fn
}

func policySourceFunction(name string, fn any, file string, d *render.Data) any {
	switch name {
	case "json":
		return guardedTemplateJSON
	case "datasource", "ds":
		return func(alias string, args ...string) (any, error) {
			return Datasource(d, file, alias, false, args...)
		}
	case "include":
		return func(alias string, args ...string) (any, error) {
			return Datasource(d, file, alias, true, args...)
		}
	case "datasourceReachable":
		return func(alias string, args ...string) (bool, error) {
			_, err := Datasource(d, file, alias, true, args...)
			if err != nil && isPolicyOutcome(err) {
				return false, err
			}
			// Like native gomplate, any other failure (unknown alias, fetch error) is simply "not reachable".
			return err == nil, nil
		}
	// These namespaces hide their destinations inside the provider SDK.
	case "aws", "gcp":
		return func() (any, error) {
			return nil, fmt.Errorf("%w: provider template namespace has no guarded source collector", errUtils.ErrPolicyInputUnavailable)
		}
	}
	return fn
}

// isPolicyOutcome reports whether err is a genuine policy decision that must fail closed.
// Input-unavailable and input-invalid errors are excluded because datasource reads wrap
// ordinary failures (HTTP errors, unknown aliases) in those sentinels.
func isPolicyOutcome(err error) bool {
	for _, sentinel := range []error{errUtils.ErrPolicyDenied, errUtils.ErrPolicyEvaluation, errUtils.ErrPolicyInvalid, errUtils.ErrPolicyRequirements, errUtils.ErrPolicyEngineUnknown} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}

func templateCallError(out []reflect.Type, err error) []reflect.Value {
	values := make([]reflect.Value, len(out))
	for i := range values {
		values[i] = reflect.Zero(out[i])
	}
	values[len(values)-1] = reflect.ValueOf(err)
	return values
}

func admitTemplateCall(name, file string, args []reflect.Value) error {
	if err := guard.Function(context.Background(), name, Engine, guard.FileOrigin(file)); err != nil {
		return err
	}
	if name == "getHostByName" && len(args) > 0 {
		return guard.Source(context.Background(), "template.dns", "dns://"+fmt.Sprint(args[0].Interface()), file)
	}
	return nil
}
