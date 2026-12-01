# YAML and HCL stack examples

Use `yaml stack-example` as the info string on a stack manifest code fence. The docs build generates a native HCL tab
from the YAML and keeps the selected format across examples. Write ordinary
YAML function tags in the source. For example, `!env AWS_REGION` renders as
`atmos::env("AWS_REGION")` in the HCL tab. Use ordinary code fences for CLI
configuration, Terraform modules, and examples that need YAML anchors or aliases.
