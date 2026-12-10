# Replace tofuenv with the Atmos Toolchain

This reference describes how to replace [tofuenv](https://github.com/tofuutils/tofuenv) with the
Atmos toolchain. For the decision guide, see [../SKILL.md](../SKILL.md). For the full toolchain
feature reference, see [atmos-toolchain](../../atmos-toolchain/SKILL.md).

The user can also manage Terraform versions with tfenv, or Terragrunt versions with
tenv. In that case, see [from-tfenv.md](from-tfenv.md) and [from-tenv.md](from-tenv.md). The steps
are the same. Only the tool differs.

## Overview

tofuenv has one purpose. It pins an OpenTofu version. Use an `.opentofu-version` file (a single
bare version string), or use the `tofuenv use X.Y.Z` command.

The Atmos equivalent is one line in `.tool-versions`. For the common case, this migration is
mechanical. The one gap is tofuenv's partial or range-based version selectors. See Functional Gaps.

## Before / After

**Before:**
```text
# .opentofu-version
1.10.3
```
You can also set the version with the `tofuenv use 1.10.3` command. This command switches the
active version by recording it in `~/.tofuenv/version`, the global default. It does not write
`.opentofu-version`. To write a per-project pin instead, run `tofuenv use 1.10.3` followed by
`tofuenv pin`. `tofuenv pin` writes the currently active version to `.opentofu-version` in the
current directory.

**After:**
```text
# .tool-versions
opentofu 1.10.3
```
```yaml
# atmos.yaml
toolchain:
  aliases:
    opentofu: opentofu/opentofu
  registries:
    - name: aqua
      type: aqua
      source: https://github.com/aquaproj/aqua-registry/pkgs
      ref: v4.550.0
      priority: 10
components:
  terraform:
    command: tofu # tell Atmos to invoke the OpenTofu binary
```
```bash
atmos toolchain install
```

## Steps

1. **Read the current pin.** Run `cat .opentofu-version` if the file exists. Otherwise, run
  `tofuenv version-name` to find the active version.
2. **Set the project pin.** Put `opentofu <version>` in the project’s `.tool-versions`, replacing
  any existing version list for that tool. Create the file if needed.
3. **Add the `toolchain:` block to `atmos.yaml`** if the repository does not already have one.
  Set `components.terraform.command: tofu`. This makes `atmos terraform` invoke OpenTofu instead
  of Terraform (see Before/After above).
4. **Verify the setup.** Run `atmos toolchain install`, then run `atmos toolchain which opentofu`.
  Confirm that `atmos terraform plan <component> -s <stack>` uses the expected version.
5. **Promote the version to `dependencies.tools`** on the specific component. Do this if the
  version must apply only to that component's execution context, not to the whole repository as
  a default. See the "Default Rule" in [atmos-toolchain](../../atmos-toolchain/SKILL.md).
6. **Remove `.opentofu-version` and uninstall tofuenv last.** Do this only after the team
  verifies that `atmos terraform` commands resolve the correct version without it.

## Command Mapping

| tofuenv command | Atmos toolchain equivalent |
|---|---|
| `tofuenv install 1.10.3` | `atmos toolchain install opentofu@1.10.3` |
| `tofuenv use 1.10.3` (switches the global default in `~/.tofuenv/version`) | `atmos toolchain set --tool-versions "$HOME/.tool-versions" opentofu 1.10.3` (writes only the named file) |
| `tofuenv pin` (writes `.opentofu-version` in the current directory) | `atmos toolchain add opentofu@1.10.3 --default` (replaces the project version list for this tool) |
| `tofuenv version-name` | `atmos toolchain get opentofu` |
| `tofuenv list` (installed versions) | `atmos toolchain list` |
| `tofuenv list-remote` (available versions) | `atmos toolchain get opentofu --all --limit 0` |
| `tofuenv uninstall 1.10.3` | `atmos toolchain uninstall opentofu@1.10.3` |

Atmos reads the configured project versions file. To use the home file, select it explicitly
with `--tool-versions "$HOME/.tool-versions"` on the toolchain command. Projects do not inherit
its pins automatically.

## Shell Integration

tofuenv works through shimming. Its installer adds `~/.tofuenv/bin` to `PATH`. It typically does
this with `export PATH="$HOME/.tofuenv/bin:$PATH"` in `~/.bashrc` or `~/.zshrc`. The `tofu` shim
reads the nearest `.opentofu-version` file on every invocation. Plain `tofu` always resolves to
the correct version in any shell. This needs no per-project setup.

**The Atmos toolchain does not do this by default.** Atmos resolves tools declared in
`.tool-versions` (the project-wide default) or `dependencies.tools` (a scoped override) and injects
them into `PATH` only for the duration of one `atmos <subcommand>` invocation. Plain `tofu` in your
shell does not pick up the Atmos-managed version unless you opt in to shell integration. This is a
**supported mode**, not a limitation. Use `atmos toolchain env` to export the resolved `PATH` into
your interactive shell:

**Bash** (add to `~/.bashrc`):
```bash
eval "$(atmos toolchain env --format=bash)"
```

**Zsh** (add to `~/.zshrc`):
```zsh
eval "$(atmos toolchain env --format=bash)"
```
Atmos has no separate `--format=zsh` option. The `bash` format emits plain POSIX
`export PATH=...` syntax. Zsh evaluates this syntax the same way.

**Fish** (add to `~/.config/fish/config.fish`):
```fish
atmos toolchain env --format=fish | source
```

**PowerShell** (add to `$PROFILE`):
```powershell
Invoke-Expression (atmos toolchain env --format powershell | Out-String)
```

Verify with `which tofu` (`Get-Command tofu` on PowerShell). The result must point to the Atmos
toolchain install directory, not the tofuenv shim.

Run `atmos` commands, including the shell integration commands above, from the directory that
contains `atmos.yaml`. If your shell is in a different directory, add `--chdir /path/to/project`
(short form `-C /path/to/project`) to the command.

**Switching projects.** Shell activation prepends installed tools to the current `PATH`.
If the new project has a missing or undeclared tool, the old executable can still be found.
Start a fresh terminal without the previous project's tool paths, or restore your pre-activation
`PATH`. In the new project, run `atmos toolchain install`, activate using the command for your
shell above, and verify `command -v tofu` (PowerShell: `Get-Command tofu`).

For OpenTofu components configured with `components.terraform.command: tofu`, `atmos terraform`
resolves the tool for each invocation.

## Functional Gaps

- **Version selectors.** Use an exact release in the project’s `.tool-versions`. That file and
  the toolchain CLI do not resolve SemVer ranges. For a managed component, declare a range in
  `dependencies.tools` to resolve a matching version during execution. `atmos version track`
  also accepts SemVer ranges.

## Cross-Links

- [atmos-toolchain SKILL.md](../../atmos-toolchain/SKILL.md): covers `.tool-versions`,
  `dependencies.tools`, and version spec syntax.
- [atmos-toolchain commands-reference.md](../../atmos-toolchain/references/commands-reference.md):
  full CLI command reference.
- [from-tfenv.md](from-tfenv.md): the same steps, for Terraform.
- [from-tenv.md](from-tenv.md): the same steps, for tenv's multi-tool version files.
