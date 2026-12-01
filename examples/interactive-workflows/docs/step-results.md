# Pass workflow results between steps

Steps can access previous step results using Go templates.

```yaml
steps:
  - name: select_env
    type: choose
    prompt: "Select environment"
    options: [dev, staging, prod]

  - name: show_env
    type: toast
    level: info
    content: "You selected: {{ .steps.select_env.value }}"
```

## Template variables

- `{{ .steps.<name>.value }}` — Primary value from step
- `{{ .steps.<name>.values }}` — Array of values (multi-select)
- `{{ .steps.<name>.metadata.<key> }}` — Metadata (exit_code, stdout, stderr)
- `{{ .steps.<name>.skipped }}` — Whether step was skipped
- `{{ .steps.<name>.error }}` — Error message if failed
- `{{ .env.<VAR> }}` — Environment variables

See `deploy` and `select-components` in [interactive.yaml](../stacks/workflows/interactive.yaml) for single- and multi-select examples.
