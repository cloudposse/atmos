# YAML and HCL stack examples

A YAML fence titled with a stack manifest path, such as `title="stacks/catalog/network.yaml"`, gets a format selector in its code-block header. The selection carries across examples. Selecting HCL shows the corresponding `.atmos.hcl` filename and translates Atmos tags such as `!env AWS_REGION` to `atmos::env("AWS_REGION")`.

Set `stackExamples: auto` in a page's frontmatter to also convert untitled YAML fences containing component definitions. A fragment containing only `vars` or `settings` needs a stack filename or an explicit `yaml stack-example` fence.

Use `yaml no-stack-example` to keep a particular fence in YAML. Existing tab groups keep their authored content. Automatic detection keeps the original fence when conversion fails or the example uses YAML anchors, aliases, or raw Go template directives. An explicit `stack-example` reports unsupported input as a build error.
