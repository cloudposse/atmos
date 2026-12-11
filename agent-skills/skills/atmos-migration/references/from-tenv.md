# Replace tenv with the Atmos Toolchain

This reference explains how to replace [tenv](https://github.com/tofuutils/tenv) with the Atmos
toolchain. For the skill's decision guide, see [../SKILL.md](../SKILL.md). For the full toolchain
feature reference, see [atmos-toolchain](../../atmos-toolchain/SKILL.md).

If the user manages only 1 tool, see [from-tfenv.md](from-tfenv.md) or
[from-tofuenv.md](from-tofuenv.md) instead. The steps are the same. This file covers tenv's
multi-tool scope only.

## Overview

tenv replaces tfenv and tofuenv. It is one binary that manages version pinning for 5 tools:
Terraform, OpenTofu, Terragrunt, Terramate, and Atmos itself. Each tool uses its own version
file, or a `tenv <tool> use` command.

The four infrastructure tools use `.tool-versions`. Atmos selects its own CLI version from
`version.use` in `atmos.yaml`. Start with an [independent Atmos installation](https://atmos.tools/install)
so the project pin can take effect when you invoke `atmos` without tenv.

## Version Files and Tool Names

| tenv-managed file      | Tool         | Atmos project pin     |
|-------------------------|--------------|----------------------------|
| `.terraform-version`    | Terraform    | `terraform <version>`      |
| `.opentofu-version`     | OpenTofu     | `opentofu <version>`       |
| `.terragrunt-version`   | Terragrunt   | `terragrunt <version>`     |
| `.terramate-version`    | Terramate    | `terramate <version>`      |
| `.atmos-version`        | Atmos        | `version.use` in `atmos.yaml`          |

Migrate the tools the project uses, including any that rely on a tenv fallback.

## Before / After

**Before:**
```text
# .terraform-version
1.9.8
# .terragrunt-version
0.67.0
# .atmos-version
1.234.0
```
By default, `tenv terraform use 1.9.8` selects a fallback for projects without a pin.
To write `.terraform-version` in this project, use `tenv terraform use --working-dir 1.9.8`.

**After:**
```text
# .tool-versions
terraform 1.9.8
terragrunt 0.67.0
```
```yaml
# atmos.yaml
version:
  use: "1.234.0"
toolchain:
  aliases:
    terraform: hashicorp/terraform
    terragrunt: gruntwork-io/terragrunt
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

1. **Resolve each tool where it runs, while tenv is still installed.** Inventory version
  files in the project root and its subdirectories. In each directory with a distinct
  selection, run `tenv <tool> detect` for the tools used there. Check for temporary shell
  overrides first. For example, `TFENV_TERRAFORM_VERSION` takes precedence over
  `.terraform-version`. Clear a temporary override before detecting the project pin.
  For example, if `.terraform-version` contains `latest:^1.9`, run `tenv terraform detect`.
  If it reports Terraform 1.9.8, use `terraform 1.9.8` in `.tool-versions`. Resolve tools
  that rely on a fallback from the same directory.
2. **Record the exact releases.** For each infrastructure tool, put its resolved release in
  the project's `.tool-versions`. Preserve a component-specific release in that component’s
  `dependencies.tools` for Atmos component execution. For bare shell commands, also preserve
  the nested pin as described under [Shell Integration](#shell-integration). If tenv manages
  Atmos, put the release reported by `tenv atmos detect` in `version.use` in `atmos.yaml`. If that release
  lacks the toolchain commands, agree on and test a compatible Atmos upgrade before removing tenv.
3. **Add the `toolchain:` block** to `atmos.yaml` if the repo does not already have one. See
  Before/After above. If OpenTofu is the primary binary for `atmos terraform` commands, add
  `components.terraform.command: tofu` too.
4. **Verify the setup.** Run `atmos toolchain install`, then run `atmos toolchain list`. Confirm
  each tool resolves to the expected version.
5. **Promote versions to `dependencies.tools`** on the specific component or workflow when a
  version is part of that unit's contract. Use this instead of a repo-wide default. See the
  "Default Rule" in [atmos-toolchain](../../atmos-toolchain/SKILL.md).
6. **Remove the version files and uninstall tenv last.** Do this only after the team verifies
  the independent install works. In a fresh shell with tenv removed from `PATH`, check
  `command -v atmos` (PowerShell: `Get-Command atmos`), then run `atmos describe config --query .version.use` in the project
  to check the pin. Run `atmos toolchain install` with the standalone CLI and verify the installed
  tools before deleting their pins.

## Command Mapping

`atmos toolchain set` writes to the configured versions file (by default, the project’s
`.tool-versions`). Other projects do not inherit this selection.

| tenv command | Atmos project command |
|---|---|
| `tenv terraform install 1.9.8` | `atmos toolchain install terraform@1.9.8` |
| `tenv terraform use --working-dir 1.9.8` | `atmos toolchain set terraform 1.9.8` |
| `tenv tofu install 1.10.3` | `atmos toolchain install opentofu@1.10.3` |
| `tenv tofu use --working-dir 1.10.3` | `atmos toolchain set opentofu 1.10.3` |
| `tenv terragrunt install 0.67.0` | `atmos toolchain install terragrunt@0.67.0` |
| `tenv terramate install 1.9.0` | `atmos toolchain install terramate@1.9.0` |
| `tenv atmos install 1.234.0` | `atmos version install 1.234.0` (preinstall the CLI release selected by `version.use`) |
| `tenv terraform list` (installed) | `atmos toolchain list` |
| `tenv terraform list-remote` (available) | `atmos toolchain get terraform --all --limit 0` |
| `tenv terraform detect` | `atmos toolchain get terraform` |
| `tenv terraform uninstall 1.9.8` | `atmos toolchain uninstall terraform@1.9.8` |

For the last 4 rows, replace `terraform` with `opentofu`, `terragrunt`, or `terramate` as
needed (use `opentofu`, not `tofu`, as the Atmos toolchain tool identifier).

## Shell Integration

tenv works through shims. Its installer adds `~/.tenv/bin` to `PATH`, typically with
`export PATH="$HOME/.tenv/bin:$PATH"` in `~/.bashrc` or `~/.zshrc`.

Each shim (`terraform`, `tofu`, `terragrunt`, `terramate`, `atmos`) reads its matching version
file again on every invocation. Plain commands such as `terraform` or `tofu` always resolve
correctly in any shell. This setup needs no per-project configuration.

Note: if tenv manages the Atmos CLI, its shim also intercepts the plain `atmos` command. Keep
this in mind while both tools are installed: `atmos toolchain ...` commands (used throughout
this guide) run through tenv's `atmos` shim until you remove tenv's shim directory from `PATH`
or uninstall tenv. This does not change which version of Terraform, OpenTofu, and so on the
Atmos toolchain resolves; it only affects which `atmos` binary itself runs.

**The Atmos toolchain does not do this by default.** Atmos resolves tools declared in
`.tool-versions` (the project-wide default) or `dependencies.tools` (a scoped override) and injects
them into `PATH` only for the duration of an `atmos <subcommand>` invocation. If you run one of
these tools plain in your shell, it will not use the Atmos-managed version. To use the
Atmos-managed version in your shell, opt in to shell integration.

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
`export PATH=...` output. Zsh evaluates this output the same way.

**Fish**
```fish
atmos toolchain env --format=fish | source
```

**PowerShell**
```powershell
Invoke-Expression (atmos toolchain env --format powershell | Out-String)
```

Verify the setup with `which terraform` (use `Get-Command terraform` on PowerShell). The command
must resolve under the Atmos toolchain install directory, not a tenv shim. Repeat this check for
`tofu`, `terragrunt`, and `terramate` as needed.

To select a project from another directory, pass `--chdir /path/to/project`
(short form `-C /path/to/project`) to `atmos toolchain env`.

**Switching projects.** Shell activation prepends installed tools to the current `PATH`.
If the new project has a missing or undeclared tool, the old executable can still be found.
Start a fresh terminal without the previous project's tool paths, or restore your pre-activation
`PATH`. In the new project, run `atmos toolchain install`, activate using the command for your
shell above, and verify each executable with `command -v` (PowerShell: `Get-Command`).

**Nested shell pins.** A component’s `dependencies.tools` does not change the versions
exported by `atmos toolchain env`. If the root pins Terraform 1.8.5 and a nested directory
needs 1.9.8 for bare commands, give it a separate versions file, for example
`components/network/.tool-versions` containing `terraform 1.9.8`. Include any other tools the nested shell needs in
that file (for example, the same OpenTofu pin as the root). Atmos reads the selected file
without merging in root pins. Start in the project root with its pins installed and its shell
activation in effect. In Bash or Zsh, use a subshell for the nested project:

```bash
terraform version  # root: 1.8.5
(
  set -e
  unset ATMOS_TOOL_VERSIONS
  export ATMOS_TOOLCHAIN_FILE_PATH="$PWD/components/network/.tool-versions"
  atmos toolchain install
  nested_env=$(atmos toolchain env --format=bash)
  eval "$nested_env"
  cd components/network
  terraform version  # nested: 1.9.8
)
terraform version  # back at the root: 1.8.5
```

The parent shell keeps its working directory, manifest selection and activated `PATH`.
In Fish or PowerShell, start a child shell from the activated root, clear any inherited
`ATMOS_TOOL_VERSIONS`, and set `ATMOS_TOOLCHAIN_FILE_PATH` to the nested file’s absolute path.
Install and activate the nested pins in that child, then exit it to return to the root shell.
Verify both versions before removing the nested tenv pin.

**Nested Atmos CLI pins.** The tool manifest selects infrastructure tools. Atmos selects its
own executable separately. Keep the root CLI release in `version.use` in `atmos.yaml`.
If a nested `.atmos-version` selects another release, run `tenv atmos detect` there before
migration. For example, if it reports 1.234.0, use the standalone CLI in that directory:

```bash
atmos --use-version 1.234.0 version
```

Verify the reported version before removing the nested tenv pin. Pass `--use-version 1.234.0`
to subsequent Atmos commands that need that release. The override applies to one invocation
and leaves the root project's CLI pin intact. Check the version output even when the command
exits successfully. If Atmos cannot download a missing release, it warns
`Continuing with current version`. If the cached file has lost execute permission, Atmos can
print `Switching to Atmos version` followed by `Failed to exec` and `permission denied`,
then run the command with the launching binary. Restore execute permission on the verified
cached binary and rerun the version check before using it.

For automation that requires an exact release, invoke the verified standalone executable by its
absolute path with the matching `--use-version` on each command. The shell fails if that file
is missing or cannot execute.

For Terraform and OpenTofu components, `atmos terraform` resolves the tool for each invocation.
Run Terragrunt and Terramate through a workflow or custom command with the tool declared in
`dependencies.tools`.

## Functional Gaps

- **Version selectors.** Use an exact release in the project’s `.tool-versions`. That file and
  the toolchain CLI do not resolve SemVer ranges. For a managed component, declare a range in
  `dependencies.tools` to resolve a matching version during execution. `atmos version track`
  also accepts SemVer ranges.
- **Atmos does not natively orchestrate Terragrunt or Terramate** the way it orchestrates
  Terraform and OpenTofu. Atmos toolchain can still install and pin the `terragrunt` and
  `terramate` binaries through `.tool-versions` or `dependencies.tools`. Running Terragrunt or
  Terramate is the user's own workflow or custom command. Neither is a built-in Atmos component
  type.

## Cross-Links

- [atmos-toolchain SKILL.md](../../atmos-toolchain/SKILL.md): `.tool-versions`,
  `dependencies.tools`, version spec syntax.
- [atmos-toolchain commands-reference.md](../../atmos-toolchain/references/commands-reference.md):
  full CLI command reference.
- [from-tfenv.md](from-tfenv.md) / [from-tofuenv.md](from-tofuenv.md): single-tool version of
  these same steps.
