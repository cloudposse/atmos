# Fix: Stack processing fixes for overrides, locals, imports, dependencies, auth, and config imports

**Date:** 2026-12-13

## Summary

Fixes a set of stack processing bugs: import overrides that leaked up the import chain, root-level
`overrides` that skipped every component type except Terraform and Helmfile, locals that were not scoped
per section and component, circular imports that recursed without end, `!aws.cloudformation.output`
missing from type-aware merging, abstract components offered as path candidates, required dependencies
that only graph commands reported, global `auth` missing from non-Terraform component descriptions,
`--config` files that ignored a failed required import or the `atmos.d` folders next to them,
`!append` lists in atmos.yaml that dropped the inherited list, and circular `!env` references that
overflowed the stack. Documentation now matches the behavior.

## Context

Each issue was reproduced on `main` before the fix. Some changes are gated by edition (behavior
entries in `pkg/edition/journal.yaml`, all dated 2026-12-14): a project pinned to an earlier edition,
such as 2026-12-13, keeps the old behavior for them. The other changes apply to every project,
whatever its edition pin.

Gated by edition:

- Import overrides stay in the importing manifest (`stacks.overrides_import_scope`).
- Root-level `overrides` reach every component type, including custom types (`stacks.global_overrides_all_component_types`).
- Locals are scoped per section and component, with the review follow-ups to scoped locals (`stacks.locals_scopes`).
- `atmos validate stacks` reports broken required dependencies and a dependency graph that cannot be built
  (`stacks.validate_required_dependencies`).
- `--config` files load the `atmos.d` folders next to them, with the review follow-ups to fragments
  (`config.config_file_fragments`).

Not gated (they fix errors, crashes, or output that did not match the documented behavior):

- `--config` files fail on a failed required import, a malformed import entry, or a policy denial, so a
  missing required import now fails a command that used to continue.
- Circular stack imports and circular `!env` references fail with a clear error instead of recursing.
- `!aws.cloudformation.output` takes part in type-aware merging, and the deferred merging follow-ups
  (type changes, explicit `null`, replaced parents, list merge strategies) apply to every deferred function.
- Path-based component resolution ignores abstract components.
- `!append` lists in atmos.yaml extend the list from the earlier configuration sources.
- The `auth` section of atmos.yaml shows in the described `auth` of every component type, with the runtime
  and default-identity follow-ups to auth.
- The `!env` documentation fix.

## Changes

- **Import overrides stay in the importing manifest** (edition key `stacks.overrides_import_scope`).
  An imported manifest's overrides, and the overrides it received from its own imports, were returned
  to the importer: they were applied to the components defined inline in the importing manifest and
  passed on to the manifests imported after the importer by its own importer. Now a manifest hands back
  only its own overrides, which keep applying to the manifests imported after it by the same importer
  (the documented import-order rule), and a manifest's inline components receive only the overrides
  from its importers. `internal/exec/stack_processor_overrides_scope.go`, `stack_processor_utils.go`.
- **Root-level `overrides` reach every component type** (edition key
  `stacks.global_overrides_all_component_types`). The root-level section was merged only into the
  Terraform and Helmfile override chains, so native Helm, Kubernetes, Packer, Ansible and other
  components never received it. A third chain carries the root-level overrides through imports and
  merges them over the component's own `overrides`; `helm.overrides` still takes precedence for Helm.
  `internal/exec/stack_processor_global_overrides.go`, `pkg/schema/stack_manifest_processing_result.go`.
- **Locals are scoped per section and component** (edition key `stacks.locals_scopes`). The whole
  manifest was rendered with one flat map of every section's locals, so a component's own local lost
  to a `terraform.locals` key of the same name, a Helmfile component could read `terraform.locals`,
  and a template that combined a component local with a root-level local was deferred and then
  rendered without the root-level locals. Type sections and components are now rendered with their
  own scope (root, then type section, then component locals), the rest of the manifest with the root
  locals only, and a component's declared `locals` are stored resolved so a deferred render still sees
  its whole scope. A component without `locals` of its own whose template also reads the component's
  context (for example `{{ .locals.name_prefix }}-{{ .atmos_component }}`) rendered every local as
  `<no value>` at the component stage; such a component now also receives its resolved scope, and a
  component whose templates all render while the manifest loads gets no `locals` section added.
  `internal/exec/stack_processor_locals_scopes.go`, `stack_processor_utils.go`.
- **Circular stack imports fail with a clear error.** An import that led back to a manifest still being
  processed (directly, through a chain, or through a glob matching the importer) recursed until memory
  ran out. The merge context now tracks the absolute paths on the import chain and Atmos fails with
  `ErrStackImportCycle`, listing the chain. Repeated (diamond) imports still work.
  `pkg/merge/merge_context.go`, `internal/exec/stack_processor_import_cycle.go`.
- **`!aws.cloudformation.output` takes part in type-aware merging.** It was missing from the list of
  YAML functions deferred until after merging, so unlike `!terraform.output` it was merged as a plain
  string. The reference page now lists every deferred function, adding `!aws.cloudformation.output`,
  `!ci.labels`, `!labels`, `!labels.keys`, `!labels.values` and `!tags`.
  `pkg/merge/merge_yaml_functions.go`, `website/docs/reference/yaml-function-merging.mdx`.
- **Nested `!env` documentation.** The `!env` page said that an `!env` reading another `env` entry
  that is itself a YAML function stays literal. Atmos evaluates such an entry when it is read, at any
  depth and regardless of key order; the page now says so and notes that editions before 2026-10-20
  keep the literal behavior. `website/docs/functions/yaml/env.mdx`.
- **Circular `!env` references fail with a clear error.** A cycle between `env` entries
  (`A: !env B` with `B: !env A`, or `A: !env A`) recursed until the stack overflowed. Atmos now
  follows a chain of nested `!env` references iteratively and fails with `ErrYamlFuncEnvCycle`,
  naming the chain (for example `A -> B -> A`); a chain without a cycle still resolves to the value at
  its end. `pkg/function/env_chain.go`, `internal/exec/yaml_func_utils.go`, `errors/errors.go`,
  `website/docs/functions/yaml/env.mdx`.
- **Path-based component resolution ignores abstract components.** `atmos describe component .` counted
  abstract components (`metadata.type: abstract`) as candidates, so an abstract base next to one
  deployable component made the path ambiguous. Abstract matches are dropped unless every match is
  abstract. `pkg/component/resolver.go`, `pkg/component/resolver_abstract.go`.
- **`atmos validate stacks` reports broken required dependencies** (edition key
  `stacks.validate_required_dependencies`). A required Terraform dependency (`dependencies.components`)
  whose target is missing, abstract, or disabled failed only graph-building commands. Validation now
  reports each one; optional and templated declarations, legacy `settings.depends_on`, `--exclude` runs
  and `atmos describe affected` are unaffected. `internal/exec/validate_stacks_dependencies.go`,
  `website/docs/stacks/dependencies/components.mdx`.
- **Global `auth` shows for every component type.** Runtime authentication already merged the global
  `auth` section from `atmos.yaml` for every component type, but the stack processor's merge, which
  `atmos describe component` and `atmos describe stacks` show, did it only for Terraform. It now runs
  for every type, with a component-level default identity still overriding the global default.
  Components of custom types, such as `container`, show it beneath their own `auth` too; stack-level
  `auth` still does not reach them. `internal/exec/stack_processor_merge.go`,
  `internal/exec/stack_processor_custom_auth.go`.
- **`--config` files fail closed on a failed required import.** A config file selected with `--config`
  logged a failed required import (`skip_if_missing: false`), a malformed import entry, or a policy
  denial at debug level and carried on, so commands exited 0 without the required configuration.
  These errors now fail the command, as they already did for `--config-path`; optional imports keep
  warning. `pkg/config/load_config_args.go`.
- **`--config` files load the `atmos.d` folders next to them** (edition key
  `config.config_file_fragments`). `mergeFiles` passed the `--config` file path, not its directory, to
  the fragment loader, which always reported a missing directory, so the `atmos.d` and `.atmos.d`
  folders next to a `--config` file never loaded, while the same file discovered without `--config`
  loaded them. The fragments in the file's directory now merge before the file, so the file's own
  settings take precedence, and a fragment that fails to parse fails the command. The `.atmos.d` at the
  working directory's Git root is not loaded for a `--config` file. The edition pin is read from the
  flag, `ATMOS_EDITION`, the file, or an earlier `--config` file. `pkg/config/config_file_fragments.go`,
  `pkg/config/load_config_args.go`, `website/docs/cli/configuration/configuration.mdx`.
- **`!append` lists in atmos.yaml extend the earlier sources.** An `!append` list in an atmos.yaml file was
  stored as an internal wrapper map that nothing in the configuration loader resolved, so decoding the
  setting failed or the inherited list was dropped. It is now resolved when each file loads: the items are added
  to the list that the earlier sources set (the system and home configuration, `atmos.d` and `.atmos.d`
  fragments, imports, earlier `--config` files, and a profile's base configuration), and become a plain list
  when nothing earlier sets one or the earlier value is not a list. The file's own `!append` is not merged a
  second time through its imports. `pkg/config/config_append.go`, `pkg/config/load.go`,
  `pkg/config/import_config.go`, `pkg/config/config_file_fragments.go`,
  `website/docs/functions/yaml/append.mdx`.
- **Review follow-ups to the changes above.**
  - Root-level `overrides` now also change the final `vars`, `settings`, and `env` of components of custom
    types (for example `container`), not only the `overrides` section recorded on them, with the same edition
    key as the other component types. `internal/exec/stack_processor_global_overrides.go`.
  - A scoped locals reference in an expression that also reads other fields (such as
    `{{ .locals.name }}-{{ .vars.stage }}`, a template function call, or custom delimiters) is rendered with
    the scoped local when it differs from the root-level one, instead of the root-level value; a key named
    `locals` inside a component's `vars` payload no longer hides a deferred reference.
    `internal/exec/stack_processor_locals_scopes.go`.
  - The global `auth` section merges in one pass with the stack layers, so identity names that differ only in
    case (`admin` and `ADMIN`) merge into one entry with the component's value winning, and a YAML function
    in a component's auth keeps the inherited fields of the same provider. `internal/exec/stack_processor_merge.go`.
  - `atmos validate stacks` reports a dependency graph that cannot be built (two components with the same
    `<component>-<stack>` identity) instead of passing, and a templated `required` value that follows another
    declaration of the same target defers the whole target. `internal/exec/validate_stacks_dependencies.go`.
  - A chain of `!env` references is admitted against the policy at every link, using the origin of the value
    that holds the reference. `pkg/function/env_chain.go`, `internal/exec/yaml_func_utils.go`.
  - Fragment values produced by YAML functions no longer outrank the selected `--config` file, an
    `edition: !env NAME` pin selects the fragment behavior by its resolved date, and path settings declared by
    a fragment are anchored to the directory of its config file. `pkg/config/config_file_fragments.go`,
    `pkg/config/load_config_args.go`.
  - The import cycle check compares real paths, so a manifest reached through a directory symlink is detected.
    `internal/exec/stack_processor_utils.go`.
  - A value that changes the type at a deferred path no longer hides the layers above it, for maps and lists,
    and a function replaced completely by a higher-precedence scalar is not evaluated. Both apply to every
    function evaluated after merging (for example `!terraform.output` and `!terraform.state`), not only to
    the newly added CloudFormation functions. `pkg/merge/merge_yaml_functions.go`.
  - Overrides of custom component types honor the component's own `settings.list_merge_strategy`, and are
    applied to a copy so a base component's stored declaration is not changed while another component
    inherits from it. Scoped locals also render for `index .locals "name"` and `$.locals.name` accesses.
  - Fragments that unset `commands` clear the commands of earlier `--config` files, an `edition: !env` pin is
    checked against the function policy before the variable is read, and a fragment moves a path anchor only
    when its value is the effective one.
  - After a replacing scalar, the containers above it still merge with each other, and a merge that
    restarts after a type change works on a copy of its input.
  - An explicit `null` in a higher layer replaces a function in a lower layer, as it does in ordinary merging,
    and that function is not evaluated. `pkg/merge/merge_yaml_functions.go`.
  - A higher layer that replaces a parent value with a scalar, `null`, a list, or a function discards the deferred
    functions that lower layers declared beneath it, for every function evaluated after merging, so the
    result matches ordinary merging and nothing under the replaced parent is evaluated. Descendants whose
    parent map survives are kept. Describing a component with unevaluated functions therefore no longer fails with
    a path navigation error when a function replaces a parent that a lower layer's function sits under.
    `pkg/merge/merge_yaml_functions.go`.
  - Containers that merge after a replacing scalar are copied before they are inserted, so a later merge never
    writes into a caller's nested value, and a function that an earlier pass already resolved is not run again
    because a lower layer holds an explicit `null`. `pkg/merge/merge_yaml_functions.go`.
  - A template that repeats one direct `.locals.name` reference is no longer rendered early because an unrelated
    local differs, so `.vars` it also references still sees the component's values.
    `internal/exec/stack_processor_locals_scopes.go`.
  - A fragment that declares the same `base_path` or `profiles.base_path` literal as an earlier file's YAML
    function value no longer moves the path anchor, because the earlier value stays effective.
    `pkg/config/config_file_fragments.go`.
  - The root-level `overrides` reach an inheriting custom component once, not once per base: they are recorded
    apart from the component's own overrides and applied after inheritance, while a base's own overrides are
    still inherited. `internal/exec/stack_processor_global_overrides.go`.
  - After a container type change at a deferred path, maps keep merging into maps and lists into lists according to
    the list merge strategy, in either direction, and a quoted function-like string counts as a concrete value
    under the edition with explicit YAML tags, so it replaces a parent like any other literal.
    `pkg/merge/merge_yaml_functions.go`.
  - Variable-based accesses such as `$scope.locals.name` still render with the scoped locals, and text inside a
    string that merely looks like a locals access no longer does: accesses are read from the parsed template,
    with the default or custom delimiters the manifest uses. The parser does not resolve functions, so a
    template that calls one, such as `{{ upper .locals.name }}`, is inspected too, and a template whose only
    locals access is through a variable, such as `{{ $.locals.name }}`, renders with the scoped locals.
    `internal/exec/stack_processor_locals_scopes.go`, `pkg/template/field_access.go`.
  - The `auth` section of atmos.yaml is still merged into every component type's stored `auth`, so describe output
    shows it, but runtime authentication no longer applies it a second time. A stored section is merged with the
    global configuration so that its lists are authoritative (`auth.MergeStoredComponentAuthFromConfig`), which
    removes the repeated identity and provider list entries under `list_merge_strategy: append` on the Terraform
    path and on every other path that builds an auth manager from a described component. A section that does not
    carry the global layer, such as a scoped one, still merges with the configured strategy.
    `pkg/auth/config_helpers.go`.
  - A realm that Atmos only derived for the project (from the configuration path or the default) is no longer
    stored in a component's `auth`, and a decoded component section regains the project's realm and its source, so
    a derived realm is not reported as a realm the component configured. A realm set in atmos.yaml or the
    environment keeps its source, and an explicit component realm stays a configured one.
    `internal/exec/stack_processor_merge.go`, `pkg/auth/config_helpers.go`.
  - A component identity whose `default` is a function that resolves to true clears a default identity that
    the component only inherits from atmos.yaml once the functions are evaluated, as a literal `true` does. A
    marker the component declares itself is never cleared, so two defaults declared at the same level stay a
    visible conflict. A `default` returned by a function that sets a whole identity, or the whole `identities`
    map, counts as declared by the component's layer; one that only atmos.yaml sets is still cleared. The auth
    merge and default helpers live in `pkg/auth/component_auth_merge.go` and
    `pkg/auth/component_auth_defaults.go`, with thin calls from `internal/exec`.
  - A component whose own locals can only be resolved later, with its full context, keeps the root and type
    section locals beneath its own, so that later render still sees every local in its scope. Circular locals
    still fail. `internal/exec/stack_processor_locals_scopes.go`.
  - Deferred merges combine the lists nested in maps and in list items according to the list merge strategy
    (append appends, merge merges by index, replace replaces), as the stack merge does, instead of replacing them,
    and maps that follow a list still merge with each other under every strategy. `pkg/merge/merge_yaml_functions.go`.
  - Deferred merges now follow ordinary merging in more cases. A literal that only starts with a function name
    (such as `"!aws.cloudformation.output-suffix"`) is a literal, not a function, as it is to the evaluator. An `!append` value above a function result
    appends to it. Under `append`, a scalar replaces the lists below it instead of being appended. Under `merge`,
    an overlapping list item changes only when both items are maps. A higher-precedence function that returns a
    map keeps the lower layers' values beneath it that the map does not set, with the function's own values
    winning. A function that resolves to `!unset` removes its key instead of leaving an empty value.
    `pkg/merge/merge_yaml_functions.go`, `pkg/merge/merge_deferred_fold.go`,
    `pkg/merge/merge_deferred_ancestors.go`, `pkg/merge/merge_deferred_unset.go`.
  - A template that cannot be parsed while looking for locals accesses fails with a `template parse failed`
    error, and `index . "locals"` and `index $ "locals"` count as locals accesses. `pkg/template/field_access.go`.
  - When a manifest's load-time render is deferred to each component, templates that read both locals and other
    fields stay as written, so the other fields bind to the component's values. A component whose own locals
    are deferred no longer renders templates that read one of its own locals with the section's value of the
    same name. `internal/exec/stack_processor_locals_scopes.go`.
  - The root-level `overrides` fold into a custom component's own overrides with the list merge strategy that
    the overrides' `settings` select, and an imported manifest returns only its own root-level overrides to the
    importer, so later imports of the importer receive them once. `internal/exec/stack_processor_global_overrides.go`,
    `internal/exec/stack_processor_utils.go`.
  - The import cycle error shows the chain of manifests that are being imported, not earlier sibling imports that
    were recorded for provenance. `internal/exec/stack_processor_import_cycle.go`.
  - Each root-level `overrides` declaration is applied once to a component of a type without a type-level
    overrides chain. Components record the declarations by the declaring manifest's position in the import tree
    instead of carrying merged copies, so a component declared in several manifests (for example two manifests
    matched by one glob import), a manifest imported twice, or a base declared in a sibling manifest no longer
    repeats the root-level list values under `list_merge_strategy: append`, while values that one declaration
    lists twice are kept. Built-in types fold the declarations once the top-level manifest has merged, before
    `helm.overrides`, which still takes precedence; custom types fold them after inheritance.
    `internal/exec/stack_processor_root_overrides.go`, `internal/exec/stack_processor_global_overrides.go`,
    `internal/exec/stack_processor_utils.go`.
  - A global `auth` section in atmos.yaml that only sets `integrations` is merged into the components' `auth`.
    `pkg/auth/component_auth_section.go`.
  - A fragment that sets a key to `!unset` removes the value that an earlier `--config` file set, and a literal
    `edition` pin in a `--config` file that a YAML function value from an earlier file overrides selects the
    fragment behavior by the effective edition. `pkg/config/config_file_fragments.go`.

## Validation

- New tests: `TestOverridesImportScope`, `TestOverridesImportScope_InvalidEditionPin`,
  `TestGlobalOverridesReachEveryComponentType`, `TestApplyGlobalOverridesToOtherTypes_Errors`,
  `TestScopedLocals_DescribeComponent`, `TestScopeComponentLocals_CircularLocalsFail`,
  `TestLocalsScopesEnabled_InvalidEditionPin`, `TestRenderLocalsString`, `TestCloneLocalsContext`,
  `TestRenderLocalsReferences_NestedValues`, `TestScopeManifestLocals_SkipsMalformedSections`,
  `TestProcessYAMLConfigFile_ImportCycle`, `TestProcessYAMLConfigFile_RepeatedImportIsNotACycle`,
  `TestMergeContext_SourceFiles`, `TestFindComponentMatches_AbstractComponents`,
  `TestHandleComponentMatches_AbstractBaseIsNotAmbiguous`,
  `TestValidateStacksReportsRequiredDependencyTargets`, `TestValidateStacksAcceptsSatisfiedDependencies`,
  `TestValidateStacksDependencyValidationIsOptIn`, `TestWithoutTemplatedRequiredFlags`,
  `TestMergeComponentConfigurations_GlobalAuthForEveryComponentType`,
  `TestMergeComponentConfigurations_NoGlobalAuth`, `TestMergeConfigFromCLIArgs_ConfigFileImports`,
  `TestIsFatalConfigImportError`, `TestResolveEnvChain`, `TestEnvReferences_Cycle`,
  `TestEnvReferences_ChainResolves`, `TestMergeFiles_LoadsFragmentsNextToConfigFile`,
  `TestHasDeferredLocalsReference`, `TestCustomComponentTypeAppliesEffectiveOverrides`,
  `TestScopedLocals_MixedExpressionsKeepScopedLocals`, `TestMergeComponentConfigurations_GlobalAuthIdentitySpellings`,
  `TestMergeComponentConfigurations_GlobalAuthKeepsDeferredContributions`, `TestDependencyGraphMessages_AbortedGraph`,
  `TestWithoutTemplatedRequiredFlags_EffectiveDeclaration`, `TestEnvReferences_NestedReferencesAreAdmittedByOrigin`,
  `TestResolveEnvChainAdmitsEveryNestedReference`, `TestMergeFiles_FragmentYAMLFunctionsStayBelowTheFile`,
  `TestConfigFileEditionPin_EnvTag`, `TestMergeFiles_FragmentPathSettingsAnchorToTheirFile`,
  `TestProcessYAMLConfigFile_ImportCycleThroughSymlink`, `TestApplyDeferredMerges_SkipsFunctionsReplacedByAConcreteScalar`,
  `TestApplyDeferredMerges_LaterLayersWinAfterATypeChange`, `TestInspectFieldAccess`,
  `TestScopedLocals_DeferredComponentLocalsKeepParentLocals`, `TestScopedLocals_FunctionsAndVariablesSeeScopedLocals`,
  `TestScopeComponentLocals_DeferredLocalsLayering`, `TestFunctionValuedIdentityDefaultProvenance`,
  `TestMergeComponentAuth_InheritedMarkers`, `TestWatchDefaultDeclarations_RecordsWatchedResults`, `TestClearInheritedDefaults`,
  `TestMergeDeferredValues_NestedListsFollowTheStrategy`, `TestMergeDeferredValues_MapsAboveAListMergeForEveryStrategy`,
  `TestIsAtmosYAMLFunction_UsesTheCompleteTagBoundary`, `TestApplyDeferredMerges_LiteralWithATagPrefixReplacesALookup`,
  `TestApplyDeferredMerges_AppendAboveALookup`, `TestApplyDeferredMerges_AppendStrategyFoldsScalarResults`,
  `TestApplyDeferredMerges_MergeStrategyKeepsNonMapListItems`,
  `TestApplyDeferredMerges_FunctionParentReturningAMapKeepsALowerChild`, `TestApplyDeferredMerges_UnsetRemovesTheKey`,
  `TestAppendToListAndDeleteValueAtPath`, `TestConcreteResolution_NestedUnsetRemovesTheKey`,
  `TestDeferredUnsetStaysRemovedAfterResolution`, `TestScopedLocals_MixedTemplateFollowsTheManifestRender`,
  `TestScopedLocals_DeferredComponentLocalsKeepSectionLocals`, `TestScopedLocals_DeferredLocalsAndInputs`,
  `TestFoldRootOverrides_UsesTheOverrideListMergeStrategy`, `TestRootOverridesReachLaterImportsOnce`,
  `TestProcessYAMLConfigFile_ImportCycleChainIsTheActiveAncestry`, `TestGlobalAuthSectionForComponents_IntegrationsOnly`,
  `TestMergeFiles_FragmentUnsetRemovesAnEarlierFilesKey`, `TestMergeFiles_FragmentsFollowTheEffectiveEdition`,
  `TestIsLiteralNode`, `TestUnsetKeyPaths`, `TestLoadConfig_AppendExtendsTheInheritedList`,
  `TestLoadConfig_AppendExtendsLowerSources`, `TestAppendLayerHelpers`, `TestRootOverridesApplyOncePerDeclaration`,
  `TestRootOverridesKeepIntentionalDuplicates`, `TestRootOverridesApplyOnceAcrossImports`,
  `TestRootOverridesKeepHelmTypeOverridesPrecedence`, `TestRootOverridesPinnedEditionKeepsComponentValues`,
  `TestRootOverridesDeclarationsAndRecords`, root-map cases in `TestInspectFieldAccess`,
  `TestCustomComponentTypesShowGlobalAuth`, `TestMergeCustomComponentAuth`, new `mixed` cases in `TestScopedLocals_DescribeComponent`, and new
  cases in `TestIsAtmosYAMLFunction` and `TestMergeWithDeferred`. Each bug test was run and failed
  before its fix (the import cycle test timed out, and the `!env` cycle tests overflowed the stack).
- The scoped locals and pinned-edition behavior were also checked with a built binary on a scratch
  project using `atmos describe component`.
- `go build ./...`, `go vet` and `gofumpt -l` on the changed packages, and `go test` for
  `./internal/exec`, `./pkg/merge/...`, `./pkg/edition/...`, `./pkg/stack/...`, `./pkg/schema/...`,
  `./pkg/component/...`, `./pkg/config/...`, `./pkg/function/...`, `./pkg/ai/tools/atmos/...`,
  `./cmd/stack/...`, and the
  `./tests` locals, overrides, validate and describe cases.
- golangci-lint was not run (not available in this environment); CI lint is the first lint pass.
- The website build was not run here.

## Follow-ups

None.
