# Choose workflow steps and output modes

Use [interactive.yaml](../stacks/workflows/interactive.yaml) to compare ways of
collecting and displaying data. Run each with `atmos workflow NAME -f interactive`.

| Workflow | Step behavior |
| --- | --- |
| `select-config` | Choose a YAML or JSON file and show its path |
| `credentials` | Collect a username and a masked password |
| `write-notes` | Edit multiline text and render it as Markdown |
| `build` | Show a spinner during execution |
| `format-output` | Join selected values for display |
| `full-deploy` | Combine prompts, confirmation, and a summary |

Interactive prompts require a terminal. For unattended workflows supply inputs
through configuration or environment variables. For shell steps, choose how
their output is displayed at the workflow or step level:

```yaml
workflows:
  my-workflow:
    output: log  # log | raw | viewport | none
    steps:
      - name: step1
        type: shell
        command: "echo hello"
        output: viewport  # Step-level override
```
