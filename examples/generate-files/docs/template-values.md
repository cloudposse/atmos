# Trace stack values into generated files

The [dev stack](../stacks/deploy/dev.yaml) overrides the values used by the
[component catalog](../stacks/catalog/demo.yaml). For example, the catalog
writes `{{ .vars.app_name }}` to both `config.json` and `terraform.tfvars`.

```shell
mkdir -p components/terraform/demo
atmos terraform generate files demo -s dev
cat components/terraform/demo/config.json
cat components/terraform/demo/terraform.tfvars
```

Both files contain `myapp-dev`. The JSON includes `stage` and `app_version`,
while the tfvars file contains Terraform assignments. The generated README
uses `{{ .atmos_component }}` and `{{ .atmos_stack }}` to show the originating
component and stack.

The example enables `components.terraform.auto_generate_files` in
[atmos.yaml](../atmos.yaml), so Terraform commands regenerate the files.
Make edits in the catalog or stack and regenerate to see the change.
