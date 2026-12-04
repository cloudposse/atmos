# Compare workstation and CI settings

Look at the [developer settings](../profiles/developer/settings.yaml) and
[CI settings](../profiles/ci/settings.yaml). The developer profile enables color
and detailed logs. CI disables terminal styling and selects the Info log level.

```shell
atmos describe config --profile developer --query .settings.terminal.color
atmos describe config --profile ci --query .settings.terminal.color
ATMOS_PROFILE=ci atmos describe config --query .logs.level
```

The same profile directory can hold authentication settings alongside terminal
settings. Compare [developer auth](../profiles/developer/auth.yaml) with
[CI auth](../profiles/ci/auth.yaml) to see the intended workstation SSO and
GitHub OIDC configurations. The account details in the example are placeholders.
