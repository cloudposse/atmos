# Toolchain Commands Reference

Complete reference for all `atmos toolchain` subcommands, flags, and usage patterns.

## Persistent Flags (All Commands)

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `--github-token` | `ATMOS_GITHUB_TOKEN`, `GITHUB_TOKEN` | -- | GitHub authentication token (hidden) |
| `--tool-versions` | `ATMOS_TOOL_VERSIONS` | `.tool-versions` | Path to .tool-versions file |
| `--toolchain-path` | `ATMOS_TOOLCHAIN_PATH` | XDG data dir, `.tools` fallback | Tool installation directory |

---

## atmos toolchain install

Install tools from .tool-versions or by name.

Prefer declarative `dependencies.tools` for normal Atmos execution. Use this command for manual
bootstrap, cache warming, shell setup, ad-hoc verification, or tools outside a component/workflow/
custom-command execution context.

```shell
atmos toolchain install [tool@version] [flags]
```

### Examples

```shell
atmos toolchain install                        # Warm/install .tool-versions for a shell or cache
atmos toolchain install terraform@1.9.8        # Ad-hoc install a specific version
atmos toolchain install jq                     # Bootstrap a repo-wide default tool
atmos toolchain add jq@system                  # Use the jq already on PATH
```

---

## atmos toolchain packages

Inspect the system requirements in a mixed manifest. Preview the manager and package names before applying the install. The parent `atmos toolchain install` also processes native binaries.

```shell
atmos toolchain packages status
atmos toolchain packages install --dry-run
atmos toolchain packages install --max-concurrency 2 --viewport
atmos toolchain info system:jq --output json
```

On an interactive terminal, `--viewport` shows a few lines of live manager output. The default display
keeps successful installs quiet and shows captured diagnostics on failure. Atmos groups compatible
requests for the same manager into one transaction.

For example, a project that needs OpenSSL development files can declare `headers present` in
`.tool-versions` and map that name in `atmos.yaml`. A header-only package can satisfy the
requirement without providing a command for `which` or `exec`.

```yaml
base_path: .
toolchain:
  aliases:
    headers: project/openssl-headers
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
```

For a CLI recipe, `managers.atmos: jqlang/jq` permits native fallback for jq. A distro pin such as
`1.7.1-r0` requires the matching Alpine revision. Homebrew can use an installed matching formula or
the version its formula offers. For Nix, use a flake reference with a nixpkgs commit and attribute
in `managers.nix` to pin the package source.

---

## atmos toolchain lock

With frozen mode off, run `atmos toolchain lock` to record native artifacts. A manifest-wide lock
warns and skips a system requirement that has no lockable native fallback. Naming such a requirement
explicitly (for example, `atmos toolchain lock headers` with the recipe above) returns an error.
A PATH request such as `jq system` contributes no artifact to the lock.
Enforce the lock with `toolchain.frozen_lock_file: true` or `ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE=true`.

---

## atmos toolchain update

Update one or more tools to their newest available version. If no tools are given, every tool in
.tool-versions is updated.

A tool pinned to `latest` is re-resolved to the newest version. A tool pinned to an exact version is
replaced with the newest available version and reinstalled. Tools pinned to `pr:`/`sha:`/`ref:` are
skipped — those pins are immutable by design; use `add` to change them explicitly.

```shell
atmos toolchain update [tool...] [flags]
```

### Flags

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `--dry-run` | `ATMOS_TOOLCHAIN_UPDATE_DRY_RUN` | false | Report what would change without installing anything |
| `--max-concurrency` | `ATMOS_TOOLCHAIN_MAX_CONCURRENCY` | 4 | Maximum number of tools to update concurrently |

### Examples

```shell
atmos toolchain update                              # Update every tool in .tool-versions
atmos toolchain update terraform                    # Update a single tool
atmos toolchain update terraform kubectl --dry-run  # Preview updates without installing
```

---

## atmos toolchain uninstall

Remove an installed tool.

```shell
atmos toolchain uninstall <tool@version>
```

---

## atmos toolchain add

Add a tool to the .tool-versions file.

```shell
atmos toolchain add <tool[@version]>...
```

Omitting the version requests `latest` for a native tool and `present` for a system package.

### Examples

```shell
atmos toolchain add terraform                  # Add latest version
atmos toolchain add terraform@1.9.8            # Add specific version
atmos toolchain add terraform kubectl helm     # Add multiple tools
```

---

## atmos toolchain remove

Remove a tool from the .tool-versions file.

```shell
atmos toolchain remove <tool[@version]>
```

---

## atmos toolchain set

Set the default version for a tool when multiple versions are installed.

```shell
atmos toolchain set <tool> <version>
```

---

## atmos toolchain get

Get the declared version. For a system package, `atmos toolchain get system:jq --all` lists the installed version first, followed by distinct available candidates.

```shell
atmos toolchain get [tool]
```

---

## atmos toolchain list

Show configured tools and their installed status. Filter with `--installed-only` or `--pending-only`. Host packages may have no executable, size or installation date.

```shell
atmos toolchain list
```

---

## atmos toolchain info

Display tool configuration from the registry.

```shell
atmos toolchain info <tool>
```

Shows: package type, source, supported platforms, available versions.

---

## atmos toolchain which

Show the full filesystem path to a tool binary.

```shell
atmos toolchain which <tool>
```

---

## atmos toolchain search

Search for tools across all configured registries.

```shell
atmos toolchain search <query>
```

---

## Tool aliases (configuration)

Define aliases with `toolchain.aliases` in `atmos.yaml`.

```yaml
toolchain:
  aliases:
    tf: hashicorp/terraform
```

List effective built-in and configured aliases. Configured aliases override built-in names. Targets are shown as defined, without resolving chains or querying registries:

```shell
atmos toolchain aliases
atmos toolchain aliases --format=json
atmos toolchain aliases --format=yaml
```

The default table is sorted by alias name. JSON and YAML return alias-to-target mappings. Listing does not install tools or change toolchain files.

---

## atmos toolchain exec

Execute a tool with a specific version, installing it first if needed.

```shell
atmos toolchain exec <tool>[@version] [-- args...]
```

### Examples

```shell
atmos toolchain exec terraform@1.9.8 -- plan
atmos toolchain exec jq@1.7.1 -- '.foo' file.json
```

---

## atmos toolchain env

Output PATH environment variables for shell evaluation.

```shell
atmos toolchain env [--format=bash|json|fish|powershell|github] [--relative]
```

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--format` | `bash` | Output format (bash, json, fish, powershell, github) |
| `--relative` | false | Use relative paths instead of absolute |

### Examples

```shell
eval "$(atmos toolchain env)"                         # Bash/Zsh
eval "$(atmos toolchain env --format=bash)"           # Explicit bash
atmos toolchain env --format=fish | source            # Fish
atmos toolchain env --format=powershell | Invoke-Expression  # PowerShell
atmos toolchain env --format=github                   # GitHub Actions; appends to $GITHUB_PATH when set
```

---

## atmos toolchain path

Print PATH entries for installed tools (one per line).

```shell
atmos toolchain path
```

---

## atmos toolchain du

Show disk usage of installed tools and cache.

```shell
atmos toolchain du
```

---

## atmos toolchain clean

Remove all installed tools and cached registry data.

```shell
atmos toolchain clean
```

---

## atmos toolchain registry list

List configured registries or tools in a specific registry.

```shell
atmos toolchain registry list [name]
```

### Examples

```shell
atmos toolchain registry list              # List all registries
atmos toolchain registry list aqua         # List tools in aqua registry
atmos toolchain registry list mise-public --limit 10
```

---

## atmos toolchain registry search

Search for tools across all configured registries.

```shell
atmos toolchain registry search <query>
atmos toolchain registry search jq --registry mise-public
atmos toolchain info mise:mise-public/jq --output json
```

Use the displayed mise identifier to preserve the selected catalog when inspecting or installing the tool. JSON output includes this identifier in the `Locator` field.

---

## Registry Configuration Reference

### Aqua Registry

```yaml
registries:
  - name: aqua
    type: aqua
    source: https://github.com/aquaproj/aqua-registry/tree/main/pkgs
    ref: v4.260.0           # Optional: pin to specific registry version
    priority: 10
```

Source formats:
- GitHub tree URL: `https://github.com/owner/repo/tree/ref/path`
- File path: `file://./registry.yaml` (single file)
- File directory: `file://./pkgs/` (per-package structure)

### Inline (Atmos) Registry

```yaml
registries:
  - name: custom
    type: atmos
    priority: 150
    tools:
      owner/repo:
        type: github_release          # or http
        url: "asset_{{.Version}}_{{.OS}}_{{.Arch}}.tar.gz"
        format: tar.gz                # tar.gz, zip, gz, raw
        files:
          - name: binary-name
            src: path/in/archive
```

### Supported Package Types

| Type | Description |
|------|-------------|
| `github_release` | Download from GitHub release assets |
| `http` | Download from arbitrary HTTP URL |
| `system` | Resolve a package through the recipe’s `managers` map |

### Supported Archive Formats

| Format | Description |
|--------|-------------|
| `tar.gz` | Gzip tarball |
| `zip` | ZIP archive |
| `gz` | Single gzip-compressed binary |
| `raw` | Uncompressed binary |
| `pkg` | macOS installer package |
