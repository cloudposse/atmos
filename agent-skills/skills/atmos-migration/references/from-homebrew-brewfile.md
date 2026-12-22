# Replace a Homebrew Brewfile with the Atmos Toolchain

This reference explains how to replace the CLI-tool part of a [Homebrew Brewfile](https://github.com/Homebrew/homebrew-bundle)
(`brew bundle`) with the Atmos toolchain. For the skill decision guide, see
[../SKILL.md](../SKILL.md). For the full toolchain feature reference, see
[atmos-toolchain](../../atmos-toolchain/SKILL.md).

## Scope

This migration covers only part of the Brewfile. The Atmos toolchain manages only CLI binaries.
Atmos toolchain fetches these binaries from a GitHub release or a plain HTTP download. This is
the same model Aqua uses.

The Atmos toolchain does **not** replace these items:

- `cask` entries (GUI apps)
- `mas` entries (Mac App Store apps)
- Homebrew formulae that require a build from source or a complex dependency graph

Keep these items in the Brewfile. Continue to install them with `brew bundle`. Only plain
`brew "<cli-tool>"` lines that map to a standalone, prebuilt CLI binary are migration candidates.

## Before / After

**Before** (`Brewfile`):
```ruby
tap "hashicorp/tap"

brew "hashicorp/tap/terraform"
brew "kubernetes-cli"
brew "jq"
cask "docker"
mas "Xcode", id: 497799835
```

**After** (`atmos.yaml` and `.tool-versions`, with the Brewfile reduced to items that stay out of
scope):
```yaml
# atmos.yaml
toolchain:
  aliases:
    terraform: hashicorp/terraform
    kubectl: kubernetes/kubectl
    jq: jqlang/jq
  registries:
    - name: aqua
      type: aqua
      source: https://github.com/aquaproj/aqua-registry/pkgs
      ref: v4.550.0
      priority: 10
```
```text
# .tool-versions
terraform 1.9.8
kubectl 1.28.0
jq jq-1.7.1
```
```bash
atmos toolchain install
```
```ruby
# Brewfile (slimmed -- only what Atmos toolchain doesn't cover)
cask "docker"
mas "Xcode", id: 497799835
```

## Steps

1. **Classify each Brewfile line.** A plain `brew "<formula>"` entry for a standalone CLI tool is
  a candidate. `cask` entries, `mas` entries, and formulae that pull in a heavy dependency tree
  or require a source build stay out of scope. Leave these entries in the Brewfile.
2. **Resolve each candidate's GitHub `owner/repo`.** Homebrew formula names often differ from the
  upstream GitHub repository name. This differs from asdf or aqua. For example, `kubernetes-cli`
  maps to `kubernetes/kubectl`, and `hashicorp/tap/terraform` maps to `hashicorp/terraform`.
  You must do this step manually. If the mapping is not obvious, check the formula's `homepage` or
  `url` field with `brew info <formula>`.
3. **Pick a release for each tool.** Start with `brew list --versions <formula>` and confirm
  the intended release. Use the upstream tag where required: jq 1.7.1 uses `jq-1.7.1`.
4. **Configure the registry and aliases** in `atmos.yaml` as shown above.
5. **Pin each tool using its project key.** For the example above, run
  `atmos toolchain add terraform@1.9.8 --default` for Terraform. Use the existing key. The `--default`
  flag replaces its entire version list, including any secondary pins.
6. **Verify the result.** Run `atmos toolchain install`, then run `atmos toolchain list`.
7. **Reduce the Brewfile to the out-of-scope entries only**: casks, `mas` entries, and
  source-built formulae. Continue to run `brew bundle` for these entries. Do not delete the
  Brewfile unless every line in it was a migration candidate.

## Command Mapping

| Homebrew command | Atmos toolchain equivalent |
|---|---|
| `brew bundle` (installs everything in the Brewfile) | `atmos toolchain install` (installs everything in `.tool-versions`). This covers only the CLI-tool subset, not casks or `mas` entries. |
| `brew install terraform` | `atmos toolchain install terraform@1.9.8` installs the binary and normally records the pin in `.tool-versions` for subsequent installs. Frozen lockfile mode leaves the manifest unchanged. |
| `brew list --versions terraform` | `atmos toolchain list` |
| `brew bundle dump` (generates a Brewfile from the installed state) | No direct equivalent. Build `.tool-versions` by running `atmos toolchain add` for each tool, or write the file by hand. |
| `brew uninstall terraform` | `atmos toolchain remove terraform@1.9.8` removes that project pin. To also delete the installed copy, run `atmos toolchain uninstall terraform@1.9.8` after checking other projects that share it. |
| `brew upgrade terraform` | Follow the upgrade steps below to replace the default, retain selected older releases and install the result. |

**Upgrade a pinned tool.** Suppose the current entry is `terraform 1.9.8 1.8.5` and you want
1.10.0 as the default while keeping 1.9.8 available. Use the same manifest key for both commands:

```bash
atmos toolchain add terraform@1.10.0 --default
atmos toolchain add terraform@1.9.8
```

The first command replaces both previous pins. The second appends just the release to keep,
leaving `terraform 1.10.0 1.9.8` in the manifest. For ordinary installs, run
`atmos toolchain install`. A frozen install requires a complete lock entry for each requested
version and platform. For a shared lockfile, first set `lock_file: toolchain.lock.yaml` under
`toolchain:` in the project’s `atmos.yaml`. Otherwise Atmos writes the lockfile in its install
directory. Changing the setting later does not copy those entries into the project.

From the project root, refresh the configured lockfile, then verify it with a frozen install:

```bash
ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE=false atmos toolchain lock
ATMOS_TOOLCHAIN_FROZEN_LOCK_FILE=true atmos toolchain install
```

Repeat on each required OS and architecture, passing the updated project lockfile to the next
platform so each run adds its entries to the same file. Review and commit the lockfile with
`.tool-versions` before CI runs its frozen install.

## Shell Integration

Add `eval "$(/opt/homebrew/bin/brew shellenv)"` to
`~/.bashrc` or `~/.zshrc` (use `/usr/local/bin/brew shellenv` on Intel Macs). This command puts
Homebrew's `bin` directory on `PATH` once, permanently. Every formula's binary lives in that
directory. Homebrew installs are global, not per-project, so each binary is the same version in
every shell and every directory.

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
`export PATH=...` syntax. Zsh evaluates this syntax the same way.

**Fish**
```fish
atmos toolchain env --format=fish | source
```

**PowerShell**
```powershell
Invoke-Expression (atmos toolchain env --format powershell | Out-String)
```

Verify the result with `which terraform` (use `Get-Command terraform` on PowerShell). The command
must resolve to the Atmos toolchain install directory, not Homebrew's `bin` directory.

To select a project from another directory, pass `--chdir /path/to/project`
(short form `-C /path/to/project`) to `atmos toolchain env`.

**Switching projects.** Activating a second project prepends its installed tools and leaves
earlier entries on `PATH`. A missing pin can expose the first project’s Terraform. Start a
fresh shell or restore your pre-activation `PATH`, enter the second project, install its pins,
then activate it. Check `terraform version` against the pin as well as the executable path.

For `atmos terraform` with a project pin and no explicit Terraform dependency,
`toolchain.install: auto` or `always` installs a missing pinned executable. With `declared`
or `never`, an uninstalled pin can leave the Terraform from `PATH` in use. Run
`atmos toolchain install` first to make the project’s pinned version available.

## Functional Gaps

- **The Brewfile has no native versioning. This is a behavior change, not a bug.** When you move
  these tools under the Atmos toolchain, the team gets reproducible, pinned versions for the
  first time. Flag this as an improvement. But confirm the user wants pinning, not
  always-latest, before you migrate.
- **The formula-to-repository name mapping is manual.** No registry maps Homebrew formula names
  to GitHub repositories automatically. Each candidate needs a one-time lookup.
- **The Atmos toolchain does not support casks, `mas` entries, or source-built formulae.** Do not
  propose replacement of the whole Brewfile. Only the plain CLI-binary subset is in scope.

## Cross-Links

- [atmos-toolchain SKILL.md](../../atmos-toolchain/SKILL.md): `.tool-versions`,
  `dependencies.tools`, registries, aliases.
- [atmos-toolchain commands-reference.md](../../atmos-toolchain/references/commands-reference.md):
  full CLI command reference.
