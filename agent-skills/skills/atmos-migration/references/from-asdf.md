# Replace asdf with the Atmos Toolchain

This reference describes how to replace [asdf](https://asdf-vm.com/) with the Atmos toolchain. For
the skill's decision guide, see [../SKILL.md](../SKILL.md). For the full toolchain feature
reference, see [atmos-toolchain](../../atmos-toolchain/SKILL.md).

## Overview

asdf and the Atmos toolchain read the same file format. Both use `.tool-versions`, with one
`<tool> <version>` pair per line.

When you migrate from asdf, you do not need to rewrite this file. The existing `.tool-versions`
file usually needs no changes.

Two things change: the tool download source and the install method. Atmos downloads tools from an
Atmos or Aqua registry. asdf downloads tools from an asdf plugin. asdf installs tools with the
`asdf install` command. Run `atmos toolchain install` to install the project pins.

## Before / After

**Before** (asdf-managed):
```text
# .tool-versions
terraform 1.9.8
kubectl 1.28.0
helm 3.13.0
```
```bash
asdf plugin add terraform
asdf plugin add kubectl
asdf plugin add helm
asdf install
```

**After** (Atmos-managed, same `.tool-versions` file, unchanged):
```yaml
# atmos.yaml
toolchain:
  aliases:
    terraform: hashicorp/terraform
    kubectl: kubernetes/kubectl
    helm: helm/helm
  registries:
    - name: aqua
      type: aqua
      source: https://github.com/aquaproj/aqua-registry/pkgs
      ref: v4.550.0
      priority: 10
```
```bash
atmos toolchain install
```

## Steps

1. **Select the versions file.** If it is outside the project root, set `toolchain.file_path`
  in `atmos.yaml`, or export `ATMOS_TOOLCHAIN_FILE_PATH` with the file’s absolute path.
  In Bash or Zsh, run `unset ATMOS_TOOL_VERSIONS` first. An inherited value takes precedence
  for toolchain subcommands, while `atmos terraform` uses the configured file.
2. **Add a minimal `toolchain:` block to `atmos.yaml`.** Add an `aliases:` entry for each tool
  whose asdf plugin name does not match an `owner/repo` value in the public Aqua registry. Also
  add the public Aqua registry itself as a fallback. See Before/After above for an example.
3. **Verify tool resolution.** Run `atmos toolchain install` to install every tool declared in
  `.tool-versions`. Then run `atmos toolchain list`. Run `atmos toolchain which terraform` to
  confirm the resolved binary path.
4. **Move frequently used tools to `dependencies.tools`.** `.tool-versions` is a good default for
  the whole repository's developer shell. But if a specific component, workflow, or custom
  command needs a pinned version as part of its contract, declare the tool there instead. See the
  "Default Rule" and "Where to Declare a Tool" table in
  [atmos-toolchain](../../atmos-toolchain/SKILL.md). This step is optional. It is not required
  for the migration to work.
5. **Remove the asdf shims last.** First confirm that `atmos <command>` resolves tools correctly
  without the shims on `PATH`. Uninstall asdf plugins (`asdf plugin remove <name>`) or asdf
  itself only after the whole team has switched to the Atmos toolchain.

## Command Mapping

| asdf command | Atmos toolchain equivalent |
|---|---|
| `asdf plugin add terraform` | No plugin step needed. Add the tool to `toolchain.aliases`/`registries` only if the public Aqua registry does not already resolve it. |
| `asdf install` | `atmos toolchain install` |
| `asdf install terraform 1.9.8` | `atmos toolchain install terraform@1.9.8` |
| `asdf set -u terraform 1.9.8` (home-level default, asdf 0.16+; `asdf global` on older asdf) | `atmos toolchain set --tool-versions "$HOME/.tool-versions" terraform 1.9.8` (writes the home file only) |
| `asdf set terraform 1.9.8` (project-root pin, asdf 0.16+; `asdf local` on older asdf) | `atmos toolchain add terraform@1.9.8 --default` (selects 1.9.8 even if an older pin is already listed) |
| `asdf current` | `atmos toolchain list` |
| `asdf current terraform` | `atmos toolchain get terraform` |
| `asdf which terraform` | `atmos toolchain which terraform` |
| `asdf uninstall terraform 1.9.8` | `atmos toolchain uninstall terraform@1.9.8` |
| `asdf plugin list all` (browse every short-name plugin) | No exact equivalent. `atmos toolchain registry list aqua` browses every entry in the public Aqua registry. `atmos toolchain registry search <name>` matches a specific query instead of browsing everything. |
| `asdf shell terraform 1.9.8` (session-only override) | `atmos toolchain exec terraform@1.9.8 -- <args>` (one-off pinned run of the raw binary) |
| `. ~/.asdf/asdf.sh` in shell rc (shim-based, automatic) | `eval "$(atmos toolchain env --format=bash)"` after entering the project |

A home-level `.tool-versions` written by Atmos does not automatically supply defaults to
other projects. Give each project its own pin, or explicitly select the home file for that
project, for example with `export ATMOS_TOOLCHAIN_FILE_PATH="$HOME/.tool-versions"`.

For a nested asdf pin, explicitly select the nested manifest before changing the default.
For example, from the project root, run
`atmos toolchain add terraform@1.9.8 --default --tool-versions subproject/.tool-versions`.
In a fresh shell, clear any inherited `ATMOS_TOOL_VERSIONS`, then set
`ATMOS_TOOLCHAIN_FILE_PATH` to the absolute path of that file before installing and activating its tools.
Include the other pins that shell needs.
See the [nested shell example](from-tenv.md#shell-integration).

## Shell Integration

asdf uses shims to work. The line `. "$HOME/.asdf/asdf.sh"` in `~/.bashrc` or `~/.zshrc` adds
`~/.asdf/shims` to `PATH`. Each shim reads the nearest `.tool-versions` file again each time it
runs. As a result, plain `terraform` always resolves correctly in any shell, IDE terminal, or
script. This works with no per-project setup.

**The Atmos toolchain does not do this by default.** Atmos resolves and injects tools declared in
`.tool-versions` (the project-wide default) or `dependencies.tools` (a scoped override) into `PATH`
only for the duration of an `atmos <subcommand>` invocation. If you run plain `terraform` in your
shell, it will not use the Atmos-managed version. To use the Atmos-managed version in your shell,
you must opt in to shell integration. This is a supported mode, not a limitation.

Enter the directory containing the project’s `atmos.yaml`, then run the command for your
shell. It sets `PATH` for the current session. Changing directories does not run it again.

**Bash**
```bash
eval "$(atmos toolchain env --format=bash)"
```

**Zsh**
```zsh
eval "$(atmos toolchain env --format=bash)"
```
Atmos has no separate `--format=zsh` option. The `bash` format emits plain POSIX
`export PATH=...` syntax. Zsh evaluates this syntax identically to bash.

**Fish**
```fish
atmos toolchain env --format=fish | source
```

**PowerShell**
```powershell
Invoke-Expression (atmos toolchain env --format powershell | Out-String)
```

Verify the result with `which terraform` (`Get-Command terraform` on PowerShell). The command must
resolve to the Atmos toolchain install directory, not the system `terraform` or an asdf shim.

To select a project from another directory, pass `--chdir /path/to/project`
(short form `-C /path/to/project`) to `atmos toolchain env`.

**Switching projects.** Activation prepends installed tools to the existing `PATH`. If the
next project omits Terraform, activating it again can leave the previous Terraform available.
Start a fresh shell or restore your pre-activation `PATH`, enter the next project, run
`atmos toolchain install`, then activate it. For a declared Terraform pin, verify both
`command -v terraform` (PowerShell: `Get-Command terraform`) and `terraform version`.

## Functional Gaps

- **Atmos has no equivalent for plugin-specific behavior.** asdf plugins can run arbitrary shell
  commands during install. These commands can include custom build steps, post-install hooks, and
  non-standard download URLs. An Atmos tool is either an Aqua registry entry (GitHub-release or
  HTTP download) or a `type: atmos` inline registry entry. Atmos has no hook mechanism. Most
  common CLI tools work through the public Aqua registry without changes. A tool that depends on a
  custom asdf plugin script can need a custom `type: atmos` registry entry. Some such tools cannot
  migrate to Atmos at all.
- **The Atmos toolchain has no equivalent to asdf's `.tool-versions` `system` sentinel.** The
  `system` sentinel tells asdf to use the tool already on `PATH`. Atmos resolves and installs
  every declared tool instead.

## Cross-Links

- [atmos-toolchain SKILL.md](../../atmos-toolchain/SKILL.md): full `toolchain:` config reference,
  `dependencies.tools`, registries, aliases.
- [atmos-toolchain commands-reference.md](../../atmos-toolchain/references/commands-reference.md):
  full CLI command reference.
