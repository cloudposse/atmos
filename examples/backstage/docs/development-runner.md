# Test a local Atmos change in the runner

When developing Atmos itself, start in `examples/backstage` inside the Atmos source
checkout with Go installed. Build the runner with the CLI from that checkout:

```shell
atmos backstage up --runner-from-source
```

The [runner helper](../scripts/modules/runner.star) cross-compiles a Linux binary
for the runner architecture. The source stage of the [Dockerfile](../runner/Dockerfile)
copies it into the runner image. Use the source flag on its own, without a prebuilt runner image.

To return to the release binary, replace the runner and start the example normally:

```shell
atmos container down backstage-runner -s local
atmos backstage up
```
