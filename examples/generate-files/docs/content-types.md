# Choose a generated file format

| Content Type | Behavior |
|--------------|----------|
| String (multiline) | Written as-is, supports Go templates |
| Map with `.json` extension | Serialized as pretty-printed JSON |
| Map with `.yaml`/`.yml` extension | Serialized as YAML |
| Map with `.tf`/`.hcl` extension | Serialized as HCL blocks |
| Map with `.tfvars` extension | Serialized as HCL attributes (no blocks) |

## HCL generation

When using map syntax for `.tf` files, Atmos automatically handles:

- **Labeled blocks** (`variable`, `output`, `resource`, `data`, `module`, `provider`):
  ```yaml
  variable:
    app_name:
      type: string
      description: "Application name"
  ```
  This generates `variable "app_name" { type = "string" ... }`

- **Unlabeled blocks** (`terraform`, `locals`):
  ```yaml
  terraform:
    required_version: ">= 1.0.0"
  ```
  This generates `terraform { required_version = ">= 1.0.0" }`

Inside a resource block, Atmos renders a nested map as an attribute assignment.
Use a string template when Terraform requires a nested block such as
`lifecycle { prevent_destroy = true }`, or an expression such as `value = var.app_name`.
