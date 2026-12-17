# Pass arguments and flags to steps

In [advanced.yaml](../.atmos.d/advanced.yaml), `deploy component` maps
`{{ .Arguments.component }}` to `ATMOS_COMPONENT` and `{{ .Flags.stack }}` to
`ATMOS_STACK`. Its shell steps print those values. Try the two invocations below
and compare the auto-approval setting:

```shell
atmos deploy component vpc -s dev
atmos deploy component eks -s prod --auto-approve
```

The same file shows how `component_config` exposes `.ComponentConfig` to
`show-component` when a project supplies the corresponding component and stack.
For shell commands that need a fixed working directory, see `run-from-root`.
To forward arguments verbatim, see the `run` command and its use of `.TrailingArgs`.
