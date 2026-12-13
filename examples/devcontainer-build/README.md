---
title: Devcontainer (Custom Build)
tags: [DX]
cast:
  file: /casts/examples/devcontainer-build/build-config.cast
  title: atmos devcontainer build config
related_docs:
  - label: "Devcontainer commands"
    url: /cli/commands/devcontainer/
  - label: "Devcontainer configuration"
    url: /cli/configuration/devcontainer
---

# Build a Geodesic devcontainer

With Podman running, launch a [devcontainer shell](https://atmos.tools/cli/commands/devcontainer/) in the example’s custom Geodesic image.
The Dockerfile installs Atmos and the container mounts the project at `/workspace`.

```shell
atmos init examples/devcontainer-build
cd devcontainer-build
atmos devcontainer shell geodesic
```

Inside the container, run `atmos version` to check the installed CLI. Run
`exit` to return to the host.

The `geodesic` configuration in `atmos.yaml` includes `devcontainer.json`,
which selects the Dockerfile and sets the `GEODESIC_VERSION` build argument.
After editing the image configuration, rebuild and open a new shell:

```shell
atmos devcontainer shell geodesic --replace
```

## Guides

- [Configure the devcontainer build](docs/configure-the-build.md)
- [Customize and rebuild the image](docs/customize-the-image.md)
