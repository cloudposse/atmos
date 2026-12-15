# Starlark stacks

Run these commands here with a build of Atmos from this checkout. The example
uses local Terraform components without providers. No Terraform state is needed.

```shell
atmos list instances --format json
atmos validate stacks
atmos describe component api -s prod --process-functions=false
atmos describe dependents network -s prod --process-functions=false
atmos stack plan -s prod --dry-run
atmos stack export -s prod --format yaml
atmos stack export -s prod --format hcl
```

The YAML and HCL stacks each declare a network. The Starlark entry declares
another network and calls the same service factory twice. The API requests four
replicas and the worker inherits two. Change the default in
`stacks/catalog/service.star`, commit, and run
`atmos describe affected --base "$(git rev-parse HEAD^)" --process-functions=false`.
Only the worker should change.

## Authoring and export

Include `deploy/**/*.atmos.star` in the stack discovery patterns. Load local
`.star` libraries relative to the calling file with `module.load` or `load`.
Declare stacks in the entry file. Each call to `component.new` captures its
variables and settings by value. Use `component=` to select the implementation
and `kind=` to override the default Terraform kind. The declaration host has no
process, tool installation, environment, state, or lifecycle APIs. Standalone
Atmos scripts keep their own command and lifecycle APIs.

Pass a Terraform producer's `output("name")` directly in a consumer's variables.
Atmos records a dependency and defers the state lookup. Keep function processing
off for offline inspection. Normal evaluation uses the same function policies as
YAML. Call `prod.export(format="yaml")` or `prod.export(format="hcl")` after
declaring components to get that entry's current manifest as a string.

The CLI selects the logical stack, including explicitly named parents. Shared
parents support stack-level variables and settings. Export rejects other shared
global sections and conflicting components. Save exports outside discovery paths
to avoid duplicate inventory. Arithmetic and factories produce literal values.
Callbacks, cross-stack outputs, and outputs from other kinds have no supported
encoding and fail during declaration. Edit the factory or its call site directly.
