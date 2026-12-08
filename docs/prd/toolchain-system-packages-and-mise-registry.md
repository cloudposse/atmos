# Toolchain system packages and mise registry compatibility

**Status** — Implemented in PR #3839. Field tests verified real installs and repeat runs on Debian, Alpine with populated indexes, and Nix. The December 7 follow-up also verified installed BusyBox lookup on cold Alpine and added a catalog-qualified mise shorthand for copyable search results.

## User outcome

A developer on macOS and an Alpine CI job should be able to share a tool pin. Each can use a suitable local package manager, and either can obtain a verified Atmos binary when the manager cannot supply the pin. A project should also be able to require development headers, even when they have different package names and provide no executable.

System package requirements use the existing tool aliases and prioritized registries. The mise registry supplies shorthand names for Aqua-backed recipes that the native Atmos installer can verify and install. [Toolchain implementation](toolchain-implementation.md) · [Registry search](toolchain-registry-search.md)

## Common case

A single line in `.tool-versions` opts a tool into system package resolution.

```text
system:jq  1.7.1
```

By default, try `host` and then `atmos`. Infer the package name from `jq`. A team that prefers Nix sets the order once in `atmos.yaml`.

```yaml
toolchain:
  prefer: [nix, host, atmos]
```

A plain `jq 1.7.1` continues to request a native toolchain install unless the project explicitly maps it to a system recipe. The `system:` prefix and `present` value are Atmos extensions to the whitespace-delimited file format. Projects sharing that file with other consumers must account for their parser and resolver behavior.

## Full project example

```yaml
toolchain:
  prefer: [nix, host, atmos]

  aliases:
    openssl-dev: project/openssl-headers
    rg: aqua:BurntSushi/ripgrep
    json: jq

  registries:
    - name: project
      type: atmos
      priority: 150
      tools:
        project/openssl-headers:
          type: system
          managers:
            brew: openssl@3
            apt: libssl-dev
            apk: openssl-dev

        project/jq:
          type: system
          managers:
            brew: jq
            apt: jq
            apk: jq
            nix: "nixpkgs#jq"
            atmos: jqlang/jq

    - name: mise-public
      type: mise
      priority: 50

    - name: aqua-public
      type: aqua
      priority: 10
```

```text
project/jq   1.7.1
openssl-dev  present
```

The explicit `project/jq` recipe illustrates the long form of the common case. An explicit `managers` map lists all eligible managers for that recipe. The OpenSSL entry therefore skips Nix and ends with an unmet requirement if its host mapping cannot supply the headers. A curated exception can live in the built-in Atmos registry so projects can share the mapping.

## CLI experience

Use the existing toolchain verbs for the common path. The following transcript illustrates the intended output on an Alpine runner where the selected repository supplies jq 1.7.1 and the command runs with permission to install it.

```console
$ atmos toolchain add system:jq@1.7.1
$ atmos toolchain install
Installed jq 1.7.1
$ atmos toolchain which system:jq
/usr/bin/jq
$ atmos toolchain exec system:jq@1.7.1 -- --version
jq-1.7.1
```

`add` records `system:jq 1.7.1` in the configured versions file. A teammate who checks out that file starts at `install`. A second install skips satisfied requirements. Use `add --default` to replace an existing system pin. Reject a conflicting second pin with a hint to use that flag. An explicit request such as `add openssl-dev@present` records the presence requirement for the configured alias.

For a mixed manifest, the `packages` commands inspect or apply just the system requirements. With the OpenSSL alias above and the jq shorthand, an Ubuntu host might report:

```console
$ atmos toolchain packages status
REQUIREMENT  REQUEST  SELECTED PACKAGE  INSTALLED VERSION  STATE
system:jq    1.7.1    atmos:jqlang/jq   1.6-2 (apt)        pending
openssl-dev  present  apt:libssl-dev    3.0.2-0ubuntu1     installed
$ atmos toolchain packages install --dry-run
Would install jqlang/jq 1.7.1 with Atmos using the Aqua recipe
Already satisfied: apt:libssl-dev
```

Status and dry-run perform no installs. For a missing host package, dry-run prints the manager command and any required elevation. Run `atmos toolchain packages install` to apply that plan, or `atmos toolchain install` to install all declared requirements. For a header-only requirement, `which` and `exec` report that the package has no executable and point to `packages status`. Removing a declaration from the project leaves shared host packages installed.

For discovery, `atmos toolchain registry search jq --registry mise-public` returns `mise:mise-public/jq`, which preserves the selected catalog when copied into another command. For diagnostics, `atmos toolchain info system:jq` explains the effective pin, each manager considered, and the reason for the selection. In the fallback example it shows the mise shorthand, the Aqua recipe, and the installed binary path once available. Preserve machine-readable inspection via `info --output json` and keep `which` output usable in shell substitution. A failed install exits nonzero and names the failing manager and operation.

### Installer output

Keep the existing Atmos progress, completion lines and batch summary as the default. Drain stdout and stderr from every manager transaction into its own bounded diagnostic buffer. Mask secrets and sanitize terminal controls before rendering. On success, discard the buffer. On failure, print one labeled diagnostic block on stderr with the affected requirements, exit status or execution error, and the retained output. Mark truncation. CI and redirected output use this default and keep structured stdout parseable.

For two pending apt packages, show one progress row for the active transaction. The package labels use the project’s requested versions. Omit the `present` marker. Keep the manager’s executable and exact argument list in dry-run output. On completion, replace the temporary row and viewport with a result for each package.

```console
$ atmos toolchain install
⠋ Installing jq@1.7.1, libssl-dev (apt)
```

```text
✓ Installed jq@1.7.1
✓ Installed libssl-dev
```

For this example a root dry-run with the resolved Debian revision `1.7.1-3` shows `apt-get install -y -- jq=1.7.1-3 libssl-dev`. Pass each operand as a distinct argument. Exclude satisfied packages and deduplicate repeated requirements before invoking the manager.

**Live viewport.** Offer an interactive display option using the existing viewport implementation. While a manager is running, show its latest four or five lines in a temporary region under the normal progress rows. The batch renderer owns the terminal. Give the region a stable label identifying the transaction in focus, keep its focus until completion, and keep other active transactions visible in the progress rows. Workers send output events and retain their own diagnostics. Clear the viewport on completion and use the same persistent failure block as the default mode. Suspend redraw for an authorized interactive privilege prompt and restore the terminal on cancellation. Headless installs fail promptly when interaction is required. [Toolchain batch display](../../pkg/toolchain/batch_progress.go) · [Shared live viewport](../../pkg/runner/step/output_viewport.go)

### Concurrent installation

Run at most one system-manager transaction at a time per install invocation, within the existing toolchain concurrency limit. Group compatible package requests for the same manager, target database and install options into one invocation when supported. For example, apt can install jq and OpenSSL headers together while an independent Atmos binary downloads. Count the apt transaction as one running job. Leave queued transactions outside the worker pool until eligible so they cannot starve native downloads. [Existing install worker pool](../../pkg/toolchain/install.go)

Serialize Atmos mutations of each shared target across concurrent invocations. For apt and apk the target is the package database under the selected root. For brew, start conservatively with one transaction per prefix. For Nix, serialize updates to the same profile and allow Nix to schedule its own builds. Respect the manager’s own locks when other software is active. Expose lock waits as progress, bound the wait, and allow cancellation. Recheck installed state after waiting. Lock contention must never trigger an installer fallback or lock-file deletion. [Debian package locking](https://wiki.debian.org/Teams/Dpkg/FAQ#Q:_What_can_be_done_when_the_dpkg_lock_is_held.3F)

After a failed or interrupted multi-package transaction, query the manager for each requirement’s resulting state before reporting or retrying. Preserve the transaction failure even when some packages were installed. A subsequent install should act only on outstanding requirements.

**Acceptance.** Exercise quiet success, labeled stderr on failure, and a live TTY viewport that displays output before the process exits, stays within five lines, and clears on completion. Run two Atmos processes against the same target and verify serialization, state rechecks and cancellation. In a mixed batch verify that a native download overlaps the host transaction when capacity permits, competing transactions never interleave their output, and a partial failure leaves an accurate per-package status. Cover redirected output, truncated diagnostics and secrets split across writes.

## Discovery, listing and inspection

Use the existing toolchain commands throughout the discovery-to-install flow. A user must be able to copy the ID from a search result into `info`, `get` or `add` and resolve the same definition. Command examples below omit the common `atmos toolchain` prefix. [Registry discovery contract](toolchain-registry-search.md)

| User question | Command | Required behavior |
| --- | --- | --- |
| Which catalogs are configured? | `registry list` | Include named mise, Aqua and inline registries with their configured priority and source. Keep package managers in the system recipe’s metadata. |
| What does this catalog publish? | `registry list mise-public --offset 20 --limit 10` | Enumerate mise shorthand entries through the existing registry listing and caching path. Preserve deterministic ordering, pagination, supported sort choices and output formats. |
| Where can I find jq? | `search jq` or `registry search jq --registry mise-public` | Search published shorthand names, known aliases, canonical recipe IDs and descriptions. Index declared manager package names for system recipes so a search for `libssl-dev` can find `project/openssl-headers`. Honor source, limit and installation-state filters. Aggregate results follow registry priority for competing definitions of the same identity. A named registry query exposes its own definition. |
| What does this project require, and what is ready? | `list`, `list --installed-only`, `list --pending-only` | Include manifest declarations for ordinary tools, `system:` requests and aliases. A host package satisfies an entry only when the manager confirms its requested version or presence. A verified native fallback can also satisfy a system binary request. An unrelated binary on PATH cannot satisfy either check. |
| What versions can I request? | `get system:jq`, `get system:jq --all` | Default output retains the configured request. Version enumeration uses the applicable manager or resolved native recipe and identifies its source. Preserve manager-native revisions. If a manager offers only its current candidate, show that candidate and identify the limitation. Keep `present` as a requirement value. Bare `get` continues to summarize configured entries under their declared names. |
| Why did this name resolve here? | `aliases`, `info system:jq --output json` | List configured alias targets, including qualified backend references. Inspection explains the effective alias, winning registry, backend or manager, selected package and installed evidence. For a mise shorthand referencing Aqua, expose both identities. |

`packages status` is the system-requirement view of the same installed-state calculation used by `list`. Catalog browsing enumerates published definitions. An inferred request such as `system:jq` also supports direct inspection when no registry publishes a system recipe. A full inventory of every package in the distro repositories is outside the initial registry search scope.

Discovery and inspection may read cached registry metadata and query package databases. They must never install a package, elevate privileges, or rewrite project manifests or locks. Distinguish a known missing package from an unavailable registry or failed manager query. Preserve existing plain and structured output contracts, expose new metadata additively, and leave unknown install dates or sizes unset.

**Acceptance.** Exercise both search entry points, a named registry with overlapping shorthand and canonical IDs, paginated mise listing, and lookup by a distro-specific package name. Use a mixed manifest with an installed header package, a wrong-version host binary, and a satisfied native fallback. Assert that filtered list results, package status and JSON inspection agree. Check named and aggregate version output, unsupported enumeration, and cached discovery with the network unavailable.

## Resolution and precedence

| Decision | Rule |
| --- | --- |
| Which requirement? | Peel off an explicit `system:` selector and resolve the project alias once. A short target such as `json: jq` participates in discovery. An `owner/repo` target uses the existing canonical lookup. A qualified `aqua:` target selects the Aqua format and honors priority among configured Aqua registries. |
| Which manager? | Reuse an eligible installation that already satisfies the request, using `prefer` to break ties. When provisioning is required, use the first eligible candidate in `prefer`. A locally missing host package therefore stays untouched when a verified native installation already satisfies the pin. With no explicit map, infer each manager’s usual name and resolve the Atmos candidate through native discovery. YAML map order has no effect. Reject unknown preference names and diagnose circular references with the resolution path. |
| Which host? | Select apt on Debian and Ubuntu, apk on Alpine, brew on macOS, and Nix on NixOS. Use the running system’s distribution identity, including inside containers. If both apt and apk are available on an unidentified distribution, report the ambiguity and accept an explicit manager preference. |
| Which registry? | Follow explicit registry priorities, highest first. The example places the project above the built-in Atmos priority of 100. In the default configuration, keep existing Aqua shorthand resolutions and ambiguity errors. Consult the bundled mise catalog on a confirmed Aqua miss. Use `mise:jq` or explicitly order the project’s registries to select mise first. |
| Which binary? | Record the concrete executable selected for this request. Automatic invocation, `which`, `exec` and the toolchain environment must agree even if another version is on the caller’s PATH. Report header-only requirements through package status. |

The existing composite loader already gives registries priorities. It selects a tool definition before installation. Host fallback therefore belongs in requirement resolution, before a manager mutates the host. [Registry loading](../../pkg/toolchain/registry/loader.go) · [Current alias resolution](../../pkg/toolchain/installer/installer.go)

## Integration with toolchain dependencies

A stack, workflow or custom command can request a system package directly through the existing `dependencies.tools` map. The project can also expose a system recipe through an ordinary alias. For example, a stack component could declare:

```yaml
components:
  terraform:
    app:
      dependencies:
        tools:
          "system:jq": "1.7.1"
          openssl-dev: present
```

The same declarations must work without corresponding entries in `.tool-versions`. Before launching the component or its hooks, Atmos resolves jq to a concrete executable and checks that the selected manager reports the headers installed. A missing header package produces an actionable diagnostic naming the component, package and explicit install command. A header-only requirement contributes no executable or PATH entry.

**Precedence and constraints.** Preserve the existing stack-wide, component-type and component-instance merge rules and the precedence of explicit dependencies over project defaults. Normalize aliases and selectors for identity comparisons while retaining the winning declaration’s sourcing policy. For example, a component requiring `system:jq` at 1.7.1 overrides a project default of `jq 1.6` for that invocation. Resolve compatible declarations once. Report incompatible same-scope requirements for one executable with both declaration paths before starting the child process. Keep semver constraints in `dependencies.tools` working for eligible versioned tools, including native fallback. Compare native distro revisions with manager-specific rules. [Dependency resolver](../../pkg/dependencies/resolver.go) · [Constraint handling](../../pkg/dependencies/constraint.go)

**Installation policy.** Apply `toolchain.install` to each caller’s existing set of eligible dependencies. Under `never`, perform installed-only lookup. Under `declared`, consider explicit requirements plus the manifest defaults already eligible for workflows. Under `auto`, also consider the component’s selected executable and applicable companions. Under `always`, consider all usable manifest entries. These modes can authorize native provisioning according to existing policy. Mutating a host package database still requires an explicit install command. An automatic run can use a matching installed package, use an eligible native fallback, or report the provisioning command. It must preserve project declarations and enforce frozen policy on the selected source. [Install policy](../../pkg/schema/toolchain_install.go) · [Invocation environments](../../pkg/dependencies/environment.go)

**Invocation scope.** Component engines, custom commands, workflow shell steps, hooks and scanners consuming the dependency environment must receive the same executable selection as the CLI for the same effective requirements. Propagate it to nested subprocesses through the invocation’s scoped PATH and to direct launches through the resolved executable path. Selecting a system jq must not promote unrelated programs in its system directory ahead of other pinned executables. Starlark’s `dependencies.tools(name, version)` must use the same resolution rules and retain its existing restriction on changing dependencies inside parallel branches. Concurrent components with different pins must keep their own selections.

**Plugins.** Apply these rules to existing plugin-backed component execution paths that consume stack dependencies. For the separately planned plugin manifest and extension dependency contract, the host must resolve declared requirements through this same mechanism, preserve explicit provisioning and exact locked references, and reject a host candidate when it cannot meet the contract’s verification requirements. Plugin dependency installation and coordinated two-lock transactions retain their separate delivery status. [Plugin toolchain dependencies](plugins/toolchain-dependencies.md)

### Dependency acceptance cases

| Fixture | Required observation |
| --- | --- |
| Component overrides the manifest jq pin and runs a hook with a conflicting jq first on ambient PATH | The component and hook execute the selected jq, including in a child shell. A different component retains its own pin. |
| Custom command and workflow declare a system requirement without a project pin | Both resolve it. An unrelated manifest tool follows each caller’s existing install policy. Exercise all four policy modes. |
| Host provides an eligible version within a dependency constraint, or only the native fallback can satisfy it | Both paths enforce the constraint and report the actual selected source and version. |
| Header prerequisite is present, missing, or unverifiable under frozen policy | Verify package state through the manager. Fail before execution when required evidence is missing, with no implicit host mutation or frozen-lock writes. |
| Starlark and a plugin-backed engine launch a declared tool | Each uses its scoped selection even when another executable shadows it on the process PATH. |

## Version and install behavior

- **Exact tool version.** For `system:jq 1.7.1`, accept a distro build only when the adapter can establish upstream version 1.7.1. For example, Alpine revision `1.7.1-r0` can satisfy that pin. Use manager-specific version rules. Preserve epochs and distro revisions when checking a manager-native exact pin. A native pin with no portable upstream equivalent is eligible only with a manager that understands it.
- **Presence.** `present` accepts an installed package and installs a missing one at the manager’s candidate version. Repeated installation is idempotent. A native fallback for `present` requires a concrete locked or explicitly pinned native version. A system requirement accepts one requested version.
- **Homebrew and Nix.** Treat `openssl@3` as the formula name. For Nix, resolve a flake attribute such as `nixpkgs#jq`, check the supplied version, and support a revision-qualified source for reproducibility. Use a project-scoped Atmos-managed Nix profile.
- **Fallback.** An unavailable manager, a confirmed missing package, an unsatisfied pin, or a required replacement of an existing host version permits the next eligible candidate. Permission, network, integrity and installation failures terminate the operation with the manager’s diagnostic. Registry outages must remain distinguishable from a confirmed miss.
- **Host changes.** `atmos toolchain packages status` shows the selected manager, requested and installed versions, and any fallback reason. `packages install --dry-run` shows planned commands. Explicit installation may install missing host packages. Ordinary execution can reuse a matching installed package or follow the configured native install policy. It must never silently elevate, downgrade or remove a shared host package. In headless CI, report the required privilege when unavailable.
- **Locking.** Native binaries retain existing artifact verification and frozen-lock requirements. A host package version check alone cannot establish artifact identity. Until a manager has a verifiable lock representation, frozen resolution may select a matching locked native candidate or fail with the missing guarantee. Preserve the lockfile during frozen resolution. [Toolchain lock file](toolchain-lock-file.md)

## Frozen installs and mise parity

Mise 2026.12.5 treats three declarations differently in locked mode. An isolated test of a managed
Aqua jq required its platform URL and checksum. A `jq system` declaration ran the jq on PATH even
after that executable was replaced. With only bootstrap packages declared, `mise lock` found no tools
to lock. Package status still read the manager's current state. [Mise lockfile](https://mise.jdx.dev/dev-tools/mise-lock.html#strict-lockfile-mode) · [Version requests](https://mise.jdx.dev/dev-tools/versions.html) · [Bootstrap packages](https://mise.jdx.dev/bootstrap/packages/)

| Requirement | Atmos behavior in this PR | Proposed parity |
|---|---|---|
| `jq 1.7.1` | Frozen install enforces the native artifact lock for the selected platform. | Retain the artifact check and allow downloading the locked bytes. Offline execution is a separate choice. |
| `jq system` | Install skips provisioning. Execution uses the inherited PATH, including in frozen mode. Lock skips this entry. | Keep the manifest as the declaration. If lockfile inventory needs to match mise's explicit lock output, record an optional external entry naming the selector. A frozen install must also accept its absence. |
| `system:jq present` or an exact host package pin | Frozen resolution requires an eligible locked native fallback. A host-only recipe fails in this mode. | Treat an explicitly invoked `packages install` as the equivalent of mise bootstrap apply. It should check the manifest pin against live manager records and apply only the requested host changes. Keep native downloads subject to the artifact lock. |

The host-package row is a proposal. A mixed Atmos manifest combines what mise treats as two
operations. Add an explicit `atmos toolchain install --tools-only` mode for CI jobs migrating from
`mise install --locked`. This mode would process ordinary artifact and PATH declarations and report system-package
declarations as deferred. Keep the existing general frozen install strict. Run
`atmos toolchain packages install` separately when the job should apply host requirements. Automatic dependencies
must still honor the strict policy and must never initiate a host transaction. Report the selected provider and distinguish a package verified by its manager from
a checksum-verified native artifact. Frozen commands must preserve the lockfile byte for byte.

Acceptance for the proposal includes a host-only header package with no artifact entry, an
unavailable exact distro revision, a mixed manifest with an invalid native checksum, and a PATH
executable replaced between frozen runs. Use a source-pinned Nix flake or a pinned base image when
the entire machine environment must be reproducible.

## Mise registry compatibility

`type: mise` is a registry format. Its default source is the official mise tool registry. Support explicit source and revision pinning, consistent with the existing registry configuration. Users can select a mise registry without installing the mise CLI or declaring a second public Aqua registry.

Read the shorthand’s ordered backend references. Honor supported platform and version bounds and applicable backend options before choosing an entry. Start with Aqua-backed recipes. Once an entry points to `aqua:jqlang/jq`, resolve that ID through Aqua metadata and use the Atmos installer and verification policy. Skip ineligible backends. If a shorthand exists but no candidate can be honored, report its name, backend candidates and reason. Failed verification terminates installation. Search and inspection should identify both the shorthand registry and the resolved backend.

Mise’s bootstrap package mappings are supplied by projects or plugins. Its shorthand registry can provide the native `jq` fallback. Atmos supplies its own cross-manager mappings for requirements such as OpenSSL headers. [Upstream jq entry](https://github.com/jdx/mise/blob/main/registry/jq.toml) · [Mise backend precedence](https://mise.jdx.dev/dev-tools/backends/#how-mise-picks-a-backend) · [Mise bootstrap packages](https://mise.jdx.dev/bootstrap/packages/) · [Nix package references](https://mise.jdx.dev/bootstrap/packages/nix.html)

**Compatibility decision.** The December 2026 audit compared the bundled mise snapshot with the official Aqua index. Of 624 overlapping shorthands, 488 selected the same recipe, 113 selected a different recipe and 23 had no supported Aqua-backed mise target. Keeping the default lookup order for existing Aqua names preserves project selections across upgrades. [Bundled catalog revision](../../pkg/toolchain/registry/misedata/README.md)

## Delivery and acceptance

1. **Registry compatibility.** Resolve a pinned mise fixture through its Aqua recipe, verify the artifact, and expose its provenance in registry inspection. Exercise aliases to short names, canonical IDs and qualified Aqua targets, registry priority conflicts, unsupported backends and cycles.
2. **Host packages.** Verify detection, status, dry-run, explicit install and repeat install on macOS, Debian or Ubuntu, and Alpine. With both apt and apk on PATH, select the running distro’s manager. Verify headers can satisfy a requirement without a binary.
3. **End-to-end precedence.** Run the same manifest against Nix, a matching distro package, and an unavailable distro version. Check the actual path and version invoked, native fallback verification, frozen behavior, and failure propagation. Confirm existing manifests, custom registry lists and aliases retain their resolution in regression fixtures.
4. **Rollout decisions.** Before enabling mise in default discovery, measure short-name collisions against the existing Aqua index and decide how to preserve existing selections across upgrades. Finalize the storage and cleanup policy for Nix profiles and manager-specific lock evidence. Document supported managers, backends and version semantics with the feature release.
5. **Verification.** Cover at least 90% of changed executable Go statements across the implementation. Run the repository's field-test workflow on a fresh build after integration. Record the manager, platform, starting state, commands and observed outcomes so the results distinguish live package installations from simulated failures.
