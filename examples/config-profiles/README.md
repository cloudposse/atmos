---
title: Config Profiles
tags: [Stacks]
cast:
  file: /casts/examples/config-profiles/list-and-show.cast
  title: atmos config profiles
related_docs:
  - label: "Profile commands"
    url: /cli/commands/profile/usage
  - label: "Configuration profiles"
    url: /cli/configuration/profiles
  - label: "Describe configuration"
    url: /cli/commands/describe/config
  - label: "CLI Configuration"
    url: /cli/configuration
---

# Config profiles

Use [config profiles](https://atmos.tools/cli/configuration/profiles) to share a base configuration locally and in CI. Each directory under
`profiles/` contains overrides for the settings in `atmos.yaml`.

```shell
atmos init examples/config-profiles
cd config-profiles
atmos profile list
atmos profile show developer
atmos describe config --profile developer --query .logs.level
atmos describe config --profile developer --profile ci --query .logs.level
```

The developer profile sets the log level to `Debug`. Adding the CI profile
changes it to `Info` because the last profile wins for overlapping settings.

The [docs/](docs/) directory includes a [profile layering walkthrough](docs/layering-profiles.md)
that shows how reversing the profile order changes the result.

## Guides

- [Create and find a profile](docs/manage-profiles.md)
- [Compare workstation and CI settings](docs/workstation-and-ci.md)
