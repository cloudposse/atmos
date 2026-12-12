# Configure the devcontainer build

Compare the two entries in [atmos.yaml](../atmos.yaml). The `geodesic` entry
includes [devcontainer.json](../devcontainer.json) and selects Podman.
`geodesic-inline` defines the build and workspace settings directly in YAML.

Both use the example directory as the build context and select the local
[Dockerfile](../Dockerfile). The `build.args.GEODESIC_VERSION` setting selects
the base image version. The Dockerfile also accepts `ATMOS_VERSION` to select
the CLI release installed in the image.

```shell
atmos devcontainer list
atmos devcontainer shell geodesic-inline
```

Inside the shell, `/workspace` is the mounted project and `ATMOS_BASE_PATH`
points there. Ports 8080 and 3000 are listed for forwarding.
