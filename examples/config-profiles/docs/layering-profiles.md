# Layer two profiles

From the initialized example directory, inspect the terminal width in the base
configuration, then apply the developer and CI profiles in opposite orders.

```shell
atmos describe config --query .settings.terminal.max_width
atmos describe config --profile developer --profile ci --query .settings.terminal.max_width
atmos describe config --profile ci --profile developer --query .settings.terminal.max_width
```

The widths are `100`, `80`, and `120`. The last profile that sets a field wins.
The [developer settings](../profiles/developer/settings.yaml) specify 120 columns
and the [CI settings](../profiles/ci/settings.yaml) specify 80. Fields that
neither profile sets, such as `components.terraform.base_path`, keep their
value from [atmos.yaml](../atmos.yaml).
