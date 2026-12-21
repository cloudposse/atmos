# Collect input with custom commands

Run the examples in a terminal and compare their definitions in
[interactive.yaml](../.atmos.d/interactive.yaml).

| Command | What to inspect |
| --- | --- |
| `atmos deploy wizard` | Environment selection, confirmation, and a deployment summary |
| `atmos select-components` | A multi-select filter that passes the selected values to a later step |
| `atmos create-ticket` | Input, a multiline description, and a priority choice |
| `atmos collect-credentials` | Masked password input (use sample values) |
| `atmos select-config` | A file picker |
| `atmos show-environments` | A table with named columns |
| `atmos build-with-progress` | A spinner while a command runs |

Use `{{ .steps.<name>.value }}` for a single answer and
`{{ .steps.<name>.values }}` for a multi-select result.
