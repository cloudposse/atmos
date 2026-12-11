# Start Backstage with prebuilt images

Use this option when your team has published the portal and runner images from
the same revision of this example for your Docker host’s architecture. Set
`PORTAL_IMAGE` and `RUNNER_IMAGE` to their full registry references, each ending
in `@sha256:<digest>`. For a private registry, sign in with `docker login`.

If you are switching an existing installation, stop the two containers first
so Atmos can recreate them with the selected images. The Git repository and
emulator data stay available.

```shell
atmos container down backstage-runner -s local
atmos container down backstage -s local
```

From the initialized example directory, supply both images on each startup.

```shell
atmos backstage up --portal-image "$PORTAL_IMAGE" --runner-image "$RUNNER_IMAGE"
atmos backstage status
```
