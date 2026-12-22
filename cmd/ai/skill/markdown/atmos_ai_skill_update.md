Refresh installed skills from their recorded sources.

Bundled skills (installed by bare name, e.g. `atmos-terraform`) are refreshed to
the version shipped in the running `atmos` binary. Local sources are re-read, and
skills installed from a Git repository (for example GitHub) have their moving
refs resolved again. Revisions managed through `!version` follow the selected
version lock; update that lock before changing a managed revision. Upgrading the
`atmos` binary alone does not refresh a skill you already installed.

With no `<name>` given, every installed source in project scope is refreshed;
use `--scope user` for user installations. A named source or skill uses its
declaration's scope unless overridden. Skills that are already current are left
untouched, so a bare `atmos ai skill update` is safe to run repeatedly.

Skills installed by older Atmos releases may have no recorded source. Reinstall
one of those with `atmos ai skill install <source> --force` so `update` can
manage it.

Modified owned copies require `--force`; this is separate from `--yes`, which
skips confirmation. A manual installation keeps its recorded manual destination.

Flags:
  - --path selects a manual destination alongside the canonical Atmos copy;
    relative paths resolve against the current working directory, and the
    distribution flags below are ignored
  - --client (repeatable) distributes the updated skill to specific AI clients:
    claude-code, vscode, gemini
  - --all-clients distributes the updated skill to every supported AI client
  - When no --client/--all-clients is given, detected clients are used
  - --scope selects the scope: project (default) or user
  - --global is an alias for --scope user
  - --force replaces modified owned copies with the source content
  - --yes skips the confirmation prompt (for automation)
