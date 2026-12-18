# Create and find a profile

Create `profiles/team/settings.yaml` in the example directory to share settings
with the project. For example:

```yaml
settings:
  terminal:
    max_width: 110
```

```shell
atmos profile list
atmos profile show team
atmos describe config --profile team --query .settings.terminal.max_width
```

The final command should print `110`. Use `.atmos/profiles/` for project-local
profiles and ignore that directory in Git if the settings are private. Personal
profiles can live under `$XDG_CONFIG_HOME/atmos/profiles/` (normally
`~/.config/atmos/profiles/`). If a name is missing, start with `atmos profile list`.
If a value is unexpected, inspect it with `describe config` using the same profile flags.
